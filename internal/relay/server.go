// Package relay implementa o Relay Gateway: recebe as conexões de saída dos agentd
// e as liga aos terminais, comandos e anexos vindos do navegador.
package relay

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"remote-agents/internal/agenttoken"
	"remote-agents/internal/httpwatch"
	"remote-agents/internal/logging"
	"remote-agents/internal/protocol"
)

const (
	helloTimeout        = 10 * time.Second
	defaultStreamWait   = 10 * time.Second
	defaultPingInterval = 30 * time.Second
	defaultCallTimeout  = 15 * time.Second
	streamReadLimit     = 1 << 20 // 1 MiB por frame
)

// Config reúne as opções do Relay.
type Config struct {
	// AgentKeys são as chaves que conferem os tokens dos agentd (ver agenttoken).
	AgentKeys agenttoken.Keys
	// APIToken protege as rotas usadas pelo navegador: só o control plane,
	// que autentica o usuário e confere a posse da sandbox, chama o Relay.
	// Vazio desliga a verificação (apenas para testes e desenvolvimento).
	APIToken string
	// PlatformURL é o control plane, que atende as ferramentas dos agentes.
	// Vazio desliga as ferramentas.
	PlatformURL string
	// AllowedOrigins são os padrões de Origin aceitos nos WebSockets do navegador.
	AllowedOrigins []string
	// StreamTimeout é quanto o Relay espera o agentd abrir um fluxo.
	StreamTimeout time.Duration
	// PingInterval é o intervalo dos pings que detectam agentd sem resposta.
	PingInterval time.Duration
	// CallTimeout é quanto o Relay espera a resposta de um comando (criar/encerrar sessão).
	CallTimeout time.Duration
	// OwnerPing é de quanto em quanto tempo se confere a tela do dono com outra pessoa
	// no controle.
	OwnerPing time.Duration
	// Observe recebe cada pedido atendido, para as métricas; nil não mede.
	Observe httpwatch.Observer
	// Now é o relógio; nil usa o do sistema.
	Now func() time.Time
}

// Server expõe os endpoints HTTP e WebSocket do Relay.
type Server struct {
	cfg      Config
	hub      *Hub
	log      *slog.Logger
	platform http.Handler
	// boot pergunta ao control plane se um token do ambiente ainda vale.
	boot    func(ctx context.Context, claims agenttoken.Claims) error
	revoked revocations
	// strangers limita as credenciais que não têm assinatura de uma chave de agora.
	strangers renewLimiter
	renewals  renewLimiter
	// asking limita o que as sandboxes perguntam ao control plane quando voltam; ver crowd.go.
	asking *crowd
	// terminals é quantos terminais estão abertos agora.
	terminals atomic.Int64
	// seats é quem está em cada sessão; ver drive.go.
	seats seats
}

// NewServer valida a configuração e cria o Server.
func NewServer(cfg Config, log *slog.Logger) (*Server, error) {
	if err := cfg.AgentKeys.Check(); err != nil {
		return nil, fmt.Errorf("relay: chave dos agentes: %w", err)
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.StreamTimeout <= 0 {
		cfg.StreamTimeout = defaultStreamWait
	}
	if cfg.PingInterval <= 0 {
		cfg.PingInterval = defaultPingInterval
	}
	if cfg.CallTimeout <= 0 {
		cfg.CallTimeout = defaultCallTimeout
	}
	if cfg.OwnerPing <= 0 {
		cfg.OwnerPing = ownerPing
	}
	s := &Server{cfg: cfg, hub: NewHub(), log: log, asking: newCrowd(crowdMax, crowdEach, crowdLine, crowdWait)}
	if cfg.PlatformURL != "" {
		platform, err := s.newPlatformProxy(cfg.PlatformURL)
		if err != nil {
			return nil, err
		}
		s.platform, s.boot = platform, s.bootChecker(cfg.PlatformURL)
	}
	return s, nil
}

// Hub devolve o Hub usado pelo servidor.
func (s *Server) Hub() *Hub { return s.hub }

// Terminals diz quantos terminais estão abertos agora.
func (s *Server) Terminals() int { return int(s.terminals.Load()) }

// Handler devolve o roteador HTTP do Relay.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", s.handleHealth)
	mux.HandleFunc("GET /v1/sandboxes", s.api(s.handleListSandboxes))
	mux.HandleFunc("POST /v1/sandboxes/{id}/sessions", s.api(s.handleCreateSession))
	mux.HandleFunc("DELETE /v1/sandboxes/{id}/sessions/{name}", s.api(s.handleKillSession))
	mux.HandleFunc("POST /v1/sandboxes/{id}/sessions/{name}/input", s.api(s.handleSendInput))
	mux.HandleFunc("POST /v1/sandboxes/{id}/sessions/{name}/suggest", s.api(s.handleSuggest))
	mux.HandleFunc("GET /v1/sandboxes/{id}/sessions/{name}/terminal", s.api(s.handleTerminal))
	mux.HandleFunc("GET /v1/sandboxes/{id}/sessions/{name}/watch", s.api(s.handleWatch))
	mux.HandleFunc("GET /v1/sandboxes/{id}/sessions/{name}/drive", s.api(s.handleDrive))
	mux.HandleFunc("POST /v1/sandboxes/{id}/uploads", s.api(s.handleUpload))
	mux.HandleFunc("GET /v1/sandboxes/{id}/sessions/{name}/attachments", s.api(s.handleAttachments))
	mux.HandleFunc("GET /v1/sandboxes/{id}/sessions/{name}/attachments/{file}", s.api(s.handleAttachment))
	mux.HandleFunc("GET /v1/sandboxes/{id}/ports/{port}", s.api(s.handlePort))
	mux.HandleFunc("GET /v1/sandboxes/{id}/editor", s.api(s.handleEditor))
	mux.HandleFunc("PUT /v1/sandboxes/{id}/env/{name}", s.api(s.handleSetEnv))
	mux.HandleFunc("DELETE /v1/sandboxes/{id}/env/{name}", s.api(s.handleSetEnv))
	mux.HandleFunc("POST /v1/sandboxes/{id}/sessions/{name}/notes", s.api(s.handleSessionNote))
	mux.HandleFunc("POST /v1/sandboxes/{id}/profile", s.api(s.handleApplyProfile))
	mux.HandleFunc("POST /v1/sandboxes/{id}/variables", s.api(s.handleRefreshEnv))
	mux.HandleFunc("GET /v1/sandboxes/{id}/workspace", s.api(s.handleWorkspace))
	mux.HandleFunc("POST /v1/sandboxes/{id}/browser", s.api(s.handleBrowser))
	mux.HandleFunc("POST /v1/sandboxes/{id}/revoke", s.api(s.handleRevoke))
	mux.HandleFunc("POST "+protocol.AgentRenewPath, s.handleRenew)
	mux.HandleFunc("GET /v1/agent/connect", s.handleAgentConnect)
	mux.HandleFunc("GET /v1/agent/streams/{streamId}", s.handleAgentStream)
	mux.HandleFunc(protocol.AgentMCPPath, s.handlePlatform)
	mux.HandleFunc(protocol.AgentMCPServersPath+"{id}", s.handlePlatform)
	mux.HandleFunc(protocol.AgentGitPath, s.handlePlatform)
	mux.HandleFunc("GET "+protocol.AgentProfilePath, s.handlePlatform)
	mux.HandleFunc("POST "+protocol.AgentProfilePath, s.handlePlatform)
	mux.HandleFunc("GET "+protocol.AgentVariablesPath, s.handlePlatform)
	return logging.Identify(httpwatch.Watch(mux, s.log, s.cfg.Observe))
}

func (s *Server) handleHealth(w http.ResponseWriter, _ *http.Request) {
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte("ok"))
}

func (s *Server) handleListSandboxes(w http.ResponseWriter, _ *http.Request) {
	items := s.hub.List()
	for i := range items {
		items[i].Terminals, items[i].DriveEnds = s.seats.count(items[i].ID), s.seats.ends(items[i].ID)
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

// api exige o token interno do control plane nas rotas usadas pelo navegador.
func (s *Server) api(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.cfg.APIToken != "" {
			token, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
			if subtle.ConstantTimeCompare([]byte(token), []byte(s.cfg.APIToken)) != 1 {
				writeError(w, http.StatusUnauthorized, "unauthorized", "não autorizado")
				return
			}
		}
		next(w, r)
	}
}

func (s *Server) handleAgentConnect(w http.ResponseWriter, r *http.Request) {
	claims, err := s.identify(r)
	if err != nil {
		refuse(w, err)
		return
	}
	conn, err := websocket.Accept(w, r, nil)
	if err != nil {
		s.log.WarnContext(r.Context(), "handshake do agentd recusado", "erro", err)
		return
	}
	defer conn.CloseNow()
	conn.SetReadLimit(streamReadLimit)

	session, err := s.readHello(r.Context(), conn)
	if err == nil && session.info.ID != claims.SandboxID {
		err = fmt.Errorf("%w: o token é da sandbox %q", protocol.ErrInvalidMessage, claims.SandboxID)
	}
	if err != nil {
		s.log.WarnContext(r.Context(), "apresentação do agentd inválida", "erro", err)
		conn.Close(websocket.StatusPolicyViolation, "hello inválido")
		return
	}
	session.webEditor = claims.Kind == agenttoken.Editor
	if old := s.hub.register(session); old != nil {
		old.conn.Close(websocket.StatusGoingAway, "substituída por nova conexão")
	}
	defer s.hub.unregister(session)
	if s.revoked.covers(claims) { // revogada entre a conferência e o registro
		return
	}
	s.log.InfoContext(r.Context(), "agentd conectado", "sandbox", session.info.ID, "versao", session.info.Version)

	err = s.serveAgent(r.Context(), session, claims)
	s.log.InfoContext(r.Context(), "agentd desconectado", "sandbox", session.info.ID, "motivo", err)
}

// readHello lê e valida a primeira mensagem do agentd.
func (s *Server) readHello(ctx context.Context, conn *websocket.Conn) (*agentSession, error) {
	ctx, cancel := context.WithTimeout(ctx, helloTimeout)
	defer cancel()
	var msg protocol.ControlMessage
	if err := wsjson.Read(ctx, conn, &msg); err != nil {
		return nil, fmt.Errorf("lendo hello: %w", err)
	}
	if msg.Type != protocol.TypeHello {
		return nil, fmt.Errorf("%w: esperado hello, recebido %q", protocol.ErrInvalidMessage, msg.Type)
	}
	if err := msg.Validate(); err != nil {
		return nil, err
	}
	info := SandboxInfo{
		ID:          msg.SandboxID,
		Version:     msg.Version,
		ConnectedAt: time.Now().UTC(),
		Sessions:    []protocol.SessionInfo{},
		Drives:      slices.Contains(msg.Features, protocol.FeatureDrive),
		RelayDrives: true,
		Attachments: slices.Contains(msg.Features, protocol.FeatureAttachments),
		Editor:      slices.Contains(msg.Features, protocol.FeatureEditor),
		Variables:   slices.Contains(msg.Features, protocol.FeatureVariables),
	}
	return &agentSession{info: info, conn: conn, features: msg.Features, expires: make(chan time.Time, 1)}, nil
}

// serveAgent lê as mensagens do agentd (relatórios de sessões e respostas a
// comandos) e envia pings periódicos para detectar quedas.
func (s *Server) serveAgent(ctx context.Context, session *agentSession, claims agenttoken.Claims) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go s.pingLoop(ctx, session.conn, cancel)
	go s.closeWhenExpired(ctx, session, claims)
	for {
		var msg protocol.ControlMessage
		if err := wsjson.Read(ctx, session.conn, &msg); err != nil {
			return err
		}
		s.handleAgentMessage(ctx, session, msg)
	}
}

func (s *Server) handleAgentMessage(ctx context.Context, session *agentSession, msg protocol.ControlMessage) {
	if err := msg.Validate(); err != nil {
		s.log.WarnContext(ctx, "mensagem do agentd ignorada", "sandbox", session.info.ID, "erro", err)
		return
	}
	switch msg.Type {
	case protocol.TypeSessions:
		s.hub.updateSessions(session, msg.Sessions, msg.Ports)
	case protocol.TypeReply:
		if !s.hub.deliverReply(msg) {
			s.log.WarnContext(ctx, "resposta do agentd sem destinatário", "requestId", msg.RequestID)
		}
	case protocol.TypeToken:
		s.extend(ctx, session, msg.Text)
	default:
		s.log.WarnContext(ctx, "tipo de mensagem não esperado do agentd", "tipo", msg.Type)
	}
}

func (s *Server) pingLoop(ctx context.Context, conn *websocket.Conn, onFail context.CancelFunc) {
	ticker := time.NewTicker(s.cfg.PingInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			pingCtx, cancel := context.WithTimeout(ctx, s.cfg.PingInterval/2)
			err := conn.Ping(pingCtx)
			cancel()
			if err != nil {
				onFail()
				return
			}
		}
	}
}

func (s *Server) handleAgentStream(w http.ResponseWriter, r *http.Request) {
	claims, err := s.identify(r)
	if err != nil {
		refuse(w, err)
		return
	}
	ps, err := s.hub.takeStream(r.PathValue("streamId"), claims.SandboxID)
	if err != nil {
		writeError(w, http.StatusNotFound, "stream_not_found", err.Error())
		return
	}
	conn, err := websocket.Accept(w, r, nil)
	if err != nil {
		s.log.WarnContext(r.Context(), "handshake do fluxo do agentd recusado", "erro", err)
		return
	}
	defer conn.CloseNow()
	conn.SetReadLimit(streamReadLimit)
	defer s.hub.openStream(claims.SandboxID, conn)()
	if s.revoked.covers(claims) {
		return // quem pediu o fluxo desiste pelo StreamTimeout
	}

	done := make(chan struct{})
	select {
	case ps.handoff <- streamHandoff{conn: conn, done: done}:
		<-done
	case <-ps.abandoned:
		conn.Close(websocket.StatusGoingAway, "ninguém está mais esperando este fluxo")
	}
}

var errStreamTimeout = errors.New("a sandbox não respondeu a tempo")

// awaitStream espera o agentd conectar o fluxo pedido, até o StreamTimeout.
func (s *Server) awaitStream(ctx context.Context, ps *pendingStream) (streamHandoff, error) {
	timer := time.NewTimer(s.cfg.StreamTimeout)
	defer timer.Stop()
	select {
	case h := <-ps.handoff:
		return h, nil
	case <-timer.C:
		return streamHandoff{}, errStreamTimeout
	case <-ctx.Done():
		return streamHandoff{}, ctx.Err()
	}
}

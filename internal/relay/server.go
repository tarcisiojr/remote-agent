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
	// AgentKey é a chave HMAC que valida os tokens dos agentd (ver agenttoken).
	AgentKey []byte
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
	// Observe recebe cada pedido atendido, para as métricas; nil não mede.
	Observe httpwatch.Observer
}

// Server expõe os endpoints HTTP e WebSocket do Relay.
type Server struct {
	cfg      Config
	hub      *Hub
	log      *slog.Logger
	platform http.Handler
	// terminals é quantos terminais estão abertos agora.
	terminals atomic.Int64
}

// NewServer valida a configuração e cria o Server.
func NewServer(cfg Config, log *slog.Logger) (*Server, error) {
	if len(cfg.AgentKey) < agenttoken.MinKeySize {
		return nil, fmt.Errorf("relay: chave dos agentes precisa de ao menos %d bytes", agenttoken.MinKeySize)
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
	s := &Server{cfg: cfg, hub: NewHub(), log: log}
	if cfg.PlatformURL != "" {
		platform, err := s.newPlatformProxy(cfg.PlatformURL)
		if err != nil {
			return nil, err
		}
		s.platform = platform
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
	mux.HandleFunc("GET /v1/sandboxes/{id}/sessions/{name}/terminal", s.api(s.handleTerminal))
	mux.HandleFunc("POST /v1/sandboxes/{id}/uploads", s.api(s.handleUpload))
	mux.HandleFunc("GET /v1/sandboxes/{id}/ports/{port}", s.api(s.handlePort))
	mux.HandleFunc("PUT /v1/sandboxes/{id}/env/{name}", s.api(s.handleSetEnv))
	mux.HandleFunc("DELETE /v1/sandboxes/{id}/env/{name}", s.api(s.handleSetEnv))
	mux.HandleFunc("POST /v1/sandboxes/{id}/sessions/{name}/notes", s.api(s.handleSessionNote))
	mux.HandleFunc("POST /v1/sandboxes/{id}/profile", s.api(s.handleApplyProfile))
	mux.HandleFunc("GET /v1/sandboxes/{id}/workspace", s.api(s.handleWorkspace))
	mux.HandleFunc("GET /v1/agent/connect", s.handleAgentConnect)
	mux.HandleFunc("GET /v1/agent/streams/{streamId}", s.handleAgentStream)
	mux.HandleFunc(protocol.AgentMCPPath, s.handlePlatform)
	mux.HandleFunc(protocol.AgentGitPath, s.handlePlatform)
	mux.HandleFunc("GET "+protocol.AgentProfilePath, s.handlePlatform)
	mux.HandleFunc("POST "+protocol.AgentProfilePath, s.handlePlatform)
	return logging.Identify(httpwatch.Watch(mux, s.log, s.cfg.Observe))
}

func (s *Server) handleHealth(w http.ResponseWriter, _ *http.Request) {
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte("ok"))
}

func (s *Server) handleListSandboxes(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"items": s.hub.List()})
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

// agentSandbox valida o token Bearer do agentd e devolve a sandbox dele.
func (s *Server) agentSandbox(r *http.Request) (string, bool) {
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok {
		// O git só sabe enviar usuário e senha.
		if _, token, ok = r.BasicAuth(); !ok {
			return "", false
		}
	}
	id, err := agenttoken.Verify(s.cfg.AgentKey, token, time.Now())
	return id, err == nil
}

func (s *Server) handleAgentConnect(w http.ResponseWriter, r *http.Request) {
	tokenSandbox, ok := s.agentSandbox(r)
	if !ok {
		writeError(w, http.StatusUnauthorized, "unauthorized", "não autorizado")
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
	if err == nil && session.info.ID != tokenSandbox {
		err = fmt.Errorf("%w: o token é da sandbox %q", protocol.ErrInvalidMessage, tokenSandbox)
	}
	if err != nil {
		s.log.WarnContext(r.Context(), "apresentação do agentd inválida", "erro", err)
		conn.Close(websocket.StatusPolicyViolation, "hello inválido")
		return
	}
	if old := s.hub.register(session); old != nil {
		old.conn.Close(websocket.StatusGoingAway, "substituída por nova conexão")
	}
	defer s.hub.unregister(session)
	s.log.InfoContext(r.Context(), "agentd conectado", "sandbox", session.info.ID, "versao", session.info.Version)

	err = s.serveAgent(r.Context(), session)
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
	}
	return &agentSession{info: info, conn: conn}, nil
}

// serveAgent lê as mensagens do agentd (relatórios de sessões e respostas a
// comandos) e envia pings periódicos para detectar quedas.
func (s *Server) serveAgent(ctx context.Context, session *agentSession) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go s.pingLoop(ctx, session.conn, cancel)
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
	tokenSandbox, ok := s.agentSandbox(r)
	if !ok {
		writeError(w, http.StatusUnauthorized, "unauthorized", "não autorizado")
		return
	}
	ps, err := s.hub.takeStream(r.PathValue("streamId"), tokenSandbox)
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

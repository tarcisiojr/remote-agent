// Package relay implementa o Relay Gateway: recebe as conexões de saída dos agentd
// e as liga aos terminais, comandos e anexos vindos do navegador.
package relay

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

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
	// AgentToken é o segredo compartilhado que os agentd apresentam (Fase 0).
	AgentToken string
	// AllowedOrigins são os padrões de Origin aceitos nos WebSockets do navegador.
	AllowedOrigins []string
	// StreamTimeout é quanto o Relay espera o agentd abrir um fluxo.
	StreamTimeout time.Duration
	// PingInterval é o intervalo dos pings que detectam agentd sem resposta.
	PingInterval time.Duration
	// CallTimeout é quanto o Relay espera a resposta de um comando (criar/encerrar sessão).
	CallTimeout time.Duration
}

// Server expõe os endpoints HTTP e WebSocket do Relay.
type Server struct {
	cfg Config
	hub *Hub
	log *slog.Logger
}

// NewServer valida a configuração e cria o Server.
func NewServer(cfg Config, log *slog.Logger) (*Server, error) {
	if strings.TrimSpace(cfg.AgentToken) == "" {
		return nil, errors.New("relay: token dos agentes não configurado")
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
	return &Server{cfg: cfg, hub: NewHub(), log: log}, nil
}

// Hub devolve o Hub usado pelo servidor.
func (s *Server) Hub() *Hub { return s.hub }

// Handler devolve o roteador HTTP do Relay.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", s.handleHealth)
	mux.HandleFunc("GET /v1/sandboxes", s.handleListSandboxes)
	mux.HandleFunc("POST /v1/sandboxes/{id}/sessions", s.handleCreateSession)
	mux.HandleFunc("DELETE /v1/sandboxes/{id}/sessions/{name}", s.handleKillSession)
	mux.HandleFunc("GET /v1/sandboxes/{id}/sessions/{name}/terminal", s.handleTerminal)
	mux.HandleFunc("POST /v1/sandboxes/{id}/uploads", s.handleUpload)
	mux.HandleFunc("GET /v1/agent/connect", s.handleAgentConnect)
	mux.HandleFunc("GET /v1/agent/streams/{streamId}", s.handleAgentStream)
	return mux
}

func (s *Server) handleHealth(w http.ResponseWriter, _ *http.Request) {
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte("ok"))
}

func (s *Server) handleListSandboxes(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"items": s.hub.List()})
}

// authorizedAgent confere o token Bearer do agentd em tempo constante.
func (s *Server) authorizedAgent(r *http.Request) bool {
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(token), []byte(s.cfg.AgentToken)) == 1
}

func (s *Server) handleAgentConnect(w http.ResponseWriter, r *http.Request) {
	if !s.authorizedAgent(r) {
		writeError(w, http.StatusUnauthorized, "unauthorized", "não autorizado")
		return
	}
	conn, err := websocket.Accept(w, r, nil)
	if err != nil {
		s.log.Warn("handshake do agentd recusado", "erro", err)
		return
	}
	defer conn.CloseNow()
	conn.SetReadLimit(streamReadLimit)

	session, err := s.readHello(r.Context(), conn)
	if err != nil {
		s.log.Warn("apresentação do agentd inválida", "erro", err)
		conn.Close(websocket.StatusPolicyViolation, "hello inválido")
		return
	}
	if old := s.hub.register(session); old != nil {
		old.conn.Close(websocket.StatusGoingAway, "substituída por nova conexão")
	}
	defer s.hub.unregister(session)
	s.log.Info("agentd conectado", "sandbox", session.info.ID, "versao", session.info.Version)

	err = s.serveAgent(r.Context(), session)
	s.log.Info("agentd desconectado", "sandbox", session.info.ID, "motivo", err)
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
		s.handleAgentMessage(session, msg)
	}
}

func (s *Server) handleAgentMessage(session *agentSession, msg protocol.ControlMessage) {
	if err := msg.Validate(); err != nil {
		s.log.Warn("mensagem do agentd ignorada", "sandbox", session.info.ID, "erro", err)
		return
	}
	switch msg.Type {
	case protocol.TypeSessions:
		s.hub.updateSessions(session, msg.Sessions)
	case protocol.TypeReply:
		if !s.hub.deliverReply(msg) {
			s.log.Warn("resposta do agentd sem destinatário", "requestId", msg.RequestID)
		}
	default:
		s.log.Warn("tipo de mensagem não esperado do agentd", "tipo", msg.Type)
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
	if !s.authorizedAgent(r) {
		writeError(w, http.StatusUnauthorized, "unauthorized", "não autorizado")
		return
	}
	ps, err := s.hub.takeStream(r.PathValue("streamId"))
	if err != nil {
		writeError(w, http.StatusNotFound, "stream_not_found", err.Error())
		return
	}
	conn, err := websocket.Accept(w, r, nil)
	if err != nil {
		s.log.Warn("handshake do fluxo do agentd recusado", "erro", err)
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

// newID gera um identificador aleatório de 128 bits em hexadecimal.
func newID() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

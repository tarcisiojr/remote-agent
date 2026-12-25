// Package agentd implementa o daemon que roda dentro da sandbox: mantém a conexão
// de saída com o Relay e abre terminais quando o navegador pede.
package agentd

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"remote-agents/internal/agentd/browser"
	"remote-agents/internal/protocol"
	"remote-agents/internal/tlsconf"
)

const (
	readBufferSize  = 16 * 1024
	streamReadLimit = 1 << 20
	// controlReadLimit comporta o maior comando escapado (6 × MaxInputSize).
	controlReadLimit = 8 * protocol.MaxInputSize
	dialTimeout      = 10 * time.Second
	// controlDialTimeout é menor: um Relay travado aceita a conexão e não responde, e o que
	// assumiu no lugar dele já pode estar esperando.
	controlDialTimeout = 5 * time.Second
)

const (
	defaultReportInterval = 2 * time.Second
	commandTimeout        = 10 * time.Second
	// O nó do Relay que cai não fecha a conexão: sem o ping, o agentd só perceberia minutos
	// depois, pelo TCP.
	defaultPingInterval = 5 * time.Second
	defaultPingTimeout  = 10 * time.Second
)

// Config reúne as opções do agentd.
type Config struct {
	RelayURL  string // ex.: wss://relay:8080
	RelayCA   string // CA do Relay em PEM; vazio usa as CAs do sistema
	Identity  *Identity
	SandboxID string
	Version   string
	// AttachmentsDir é onde os anexos enviados pelo navegador são gravados.
	AttachmentsDir string
	// ReportInterval é o intervalo do relatório de sessões (padrão 2 s).
	ReportInterval time.Duration
	// PingInterval é de quanto em quanto tempo se confere se o Relay responde (padrão 5 s).
	PingInterval time.Duration
	// OnInput recebe o que é digitado em cada sessão; nil ignora.
	OnInput func(session string, data []byte)
	// OnDriver recebe o nome de quem começou a digitar na sandbox sem ser o dono.
	OnDriver func(name string)
	// Ports lista as portas abertas na sandbox; nil lê /proc.
	Ports func() []int
	// LocalPort é a do acesso às ferramentas, que o preview não abre.
	LocalPort int
	// Env recebe as variáveis salvas pela pessoa com a sandbox ligada; nil as recusa.
	Env *EnvFile
	// RefreshEnv busca as variáveis de agora e devolve o nome das que mudaram
	// (Variables.Refresh); nil recusa.
	RefreshEnv func(ctx context.Context) ([]string, error)
	// WaitingFor diz quais sessões pediram uma variável; nil não avisa ninguém.
	WaitingFor func(name string) []string
	// OnNote recebe o que o agente pediu à pessoa numa sessão; nil recusa.
	OnNote func(session, text, want string)
	// Workspace responde o que mudou no workspace (Workspace.Answer); nil recusa.
	Workspace func(ctx context.Context, path string) (json.RawMessage, error)
	// ApplyProfile busca e aplica o perfil de agora (Profiles.Apply); nil recusa.
	ApplyProfile func(ctx context.Context) error
	// Browser executa uma ação no navegador da sandbox (browser.Browser.Answer); nil,
	// ela não o tem, e o Relay fica sabendo pelo hello.
	Browser func(ctx context.Context, session string, req protocol.BrowserRequest) (json.RawMessage, error)
	// Editor atende por SSH o editor da pessoa; nil, a sandbox não o aceita, e o Relay fica
	// sabendo pelo hello.
	Editor *EditorServer
	// OnlyPort é a porta do editor no navegador, no ambiente dele: ali só ela é atendida, e
	// não há sessões, anexos nem ferramentas. Zero é uma sandbox.
	OnlyPort int
}

// Validate confere se a configuração está completa.
func (c Config) Validate() error {
	u, err := url.Parse(c.RelayURL)
	if err != nil || (u.Scheme != "ws" && u.Scheme != "wss") || u.Host == "" {
		return fmt.Errorf("agentd: RelayURL inválida: %q", c.RelayURL)
	}
	if c.Identity == nil || c.Identity.BootToken == "" && c.Identity.Credential == "" {
		return errors.New("agentd: nem token nem credencial configurados")
	}
	if !protocol.ValidID(c.SandboxID) {
		return fmt.Errorf("agentd: id de sandbox inválido: %q", c.SandboxID)
	}
	if c.AttachmentsDir == "" && c.OnlyPort == 0 {
		return errors.New("agentd: diretório de anexos não configurado")
	}
	if c.Editor != nil && c.LocalPort == 0 {
		return errors.New("agentd: o editor precisa saber qual é a porta das ferramentas, para não a entregar")
	}
	return nil
}

// Agent mantém a conexão com o Relay, atende pedidos de terminal, sessões e
// anexos, e informa periodicamente o estado das sessões.
type Agent struct {
	cfg      Config
	sessions SessionManager
	spawner  Spawner
	log      *slog.Logger
	client   *http.Client
	backoff  Backoff
	// refresh pede um relatório de sessões imediato (após criar ou encerrar).
	refresh chan struct{}
	// pingTimeout é quanto o Relay tem para responder ao ping.
	pingTimeout time.Duration
}

// New valida a configuração e cria o Agent.
func New(cfg Config, sessions SessionManager, spawner Spawner, log *slog.Logger) (*Agent, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	if cfg.ReportInterval <= 0 {
		cfg.ReportInterval = defaultReportInterval
	}
	if cfg.PingInterval <= 0 {
		cfg.PingInterval = defaultPingInterval
	}
	if cfg.Ports == nil {
		cfg.Ports = func() []int { return ListeningPorts("/proc") }
	}
	if cfg.Editor != nil {
		cfg.Editor.blocked = cfg.LocalPort
	}
	transport, err := tlsconf.Transport(cfg.RelayCA)
	if err != nil {
		return nil, err
	}
	return &Agent{
		client:   &http.Client{Transport: transport},
		cfg:      cfg,
		sessions: sessions,
		spawner:  spawner,
		log:      log,
		backoff:  Backoff{Min: 500 * time.Millisecond, Max: 5 * time.Second},
		refresh:  make(chan struct{}, 1),

		pingTimeout: defaultPingTimeout,
	}, nil
}

// Run conecta ao Relay e reconecta com backoff até ctx ser cancelado. A espera é sorteada,
// para as sandboxes não voltarem todas juntas, e curta: com reserva, outro Relay assume em
// segundos.
func (a *Agent) Run(ctx context.Context) error {
	for {
		err := a.connectOnce(ctx)
		if ctx.Err() != nil {
			return nil
		}
		wait := spread(a.backoff.Next())
		a.log.Warn("conexão com o relay perdida; tentando de novo", "erro", err, "espera", wait)
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(wait):
		}
	}
}

// connectOnce abre a conexão de controle, apresenta-se e atende mensagens até cair.
func (a *Agent) connectOnce(ctx context.Context) error {
	conn, err := a.dial(ctx, "/v1/agent/connect", controlDialTimeout)
	if err != nil {
		return err
	}
	defer conn.CloseNow()
	// Textos e variáveis chegam em JSON: "<" vira \u003c, seis vezes maior.
	conn.SetReadLimit(controlReadLimit)

	features := []string{protocol.FeatureSessionAgent, protocol.FeatureWatch, protocol.FeatureSuggest, protocol.FeatureDrive, protocol.FeatureAttachments}
	if a.cfg.OnlyPort != 0 {
		features = nil
	}
	if a.cfg.Browser != nil {
		features = append(features, protocol.FeatureBrowser)
	}
	if a.cfg.Editor != nil {
		features = append(features, protocol.FeatureEditor)
	}
	if a.cfg.RefreshEnv != nil {
		features = append(features, protocol.FeatureVariables)
	}
	if err := wsjson.Write(ctx, conn, protocol.NewHello(a.cfg.SandboxID, a.cfg.Version, features...)); err != nil {
		return fmt.Errorf("enviando hello: %w", err)
	}
	a.backoff.Reset()
	a.log.Info("conectado ao relay", "sandbox", a.cfg.SandboxID)

	connCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	if a.cfg.OnlyPort == 0 {
		go a.reportSessions(connCtx, conn)
	}
	go a.presentToken(connCtx, conn)
	go a.watchRelay(connCtx, conn)
	// Um aviso pode ter se perdido enquanto não havia conexão.
	go func() { _ = a.refreshEnv(ctx) }()

	for {
		var msg protocol.ControlMessage
		if err := wsjson.Read(ctx, conn, &msg); err != nil {
			return err
		}
		a.handleControl(connCtx, conn, msg)
	}
}

// watchRelay fecha a conexão quando o Relay deixa de responder.
func (a *Agent) watchRelay(ctx context.Context, conn *websocket.Conn) {
	ticker := time.NewTicker(a.cfg.PingInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		pingCtx, cancel := context.WithTimeout(ctx, a.pingTimeout)
		err := conn.Ping(pingCtx)
		cancel()
		if err != nil {
			_ = conn.CloseNow()
			return
		}
	}
}

// presentToken mostra ao Relay cada token novo: a conexão não dura mais que o
// último que ele viu.
func (a *Agent) presentToken(ctx context.Context, conn *websocket.Conn) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-a.cfg.Identity.Renewed():
			if err := wsjson.Write(ctx, conn, protocol.NewToken(a.cfg.Identity.Token())); err != nil {
				a.log.Warn("token novo não apresentado ao relay", "erro", err)
			}
		}
	}
}

// handleControl despacha cada pedido do Relay numa goroutine própria, para que
// um pedido lento (ex.: anexo grande) não trave o canal de controle.
func (a *Agent) handleControl(ctx context.Context, conn *websocket.Conn, msg protocol.ControlMessage) {
	if err := msg.Validate(); err != nil {
		a.log.Warn("mensagem de controle ignorada", "erro", err)
		return
	}
	if a.cfg.OnlyPort != 0 && (msg.Type != protocol.TypeOpenPort || msg.Port != a.cfg.OnlyPort) {
		a.log.Warn("pedido que este ambiente não atende", "tipo", msg.Type)
		return
	}
	switch msg.Type {
	case protocol.TypeOpenTerminal:
		go a.logErr("terminal encerrado com erro", msg.StreamID, func() error { return a.serveTerminal(ctx, msg) })
	case protocol.TypeWatchTerminal:
		go a.logErr("acompanhamento encerrado com erro", msg.StreamID, func() error { return a.serveWatch(ctx, msg) })
	case protocol.TypeDriveTerminal:
		go a.logErr("condução encerrada com erro", msg.StreamID, func() error { return a.serveDrive(ctx, msg) })
	case protocol.TypeOpenUpload:
		go a.logErr("anexo recusado", msg.StreamID, func() error { return a.serveUpload(ctx, msg) })
	case protocol.TypeAttachments:
		go a.answerAttachments(ctx, conn, msg)
	case protocol.TypeOpenAttachment:
		go a.logErr("anexo não enviado", msg.StreamID, func() error { return a.serveAttachment(ctx, msg) })
	case protocol.TypeOpenPort:
		go a.logErr("preview sem conexão", msg.StreamID, func() error { return a.servePort(ctx, msg) })
	case protocol.TypeOpenEditor:
		go a.logErr("editor encerrado com erro", msg.StreamID, func() error { return a.serveEditor(ctx, msg) })
	case protocol.TypeCreateSession, protocol.TypeKillSession, protocol.TypeSendInput:
		go a.answerSessionCommand(ctx, conn, msg)
	case protocol.TypeSuggestInput:
		go a.answerSuggest(ctx, conn, msg)
	case protocol.TypeSetEnv:
		go a.answerEnv(ctx, conn, msg)
	case protocol.TypeRefreshEnv:
		go a.answerRefreshEnv(ctx, conn, msg)
	case protocol.TypeSessionNote:
		go a.answerNote(ctx, conn, msg)
	case protocol.TypeWorkspace:
		go a.answerWorkspace(ctx, conn, msg)
	case protocol.TypeApplyProfile:
		go a.answerApplyProfile(ctx, conn, msg)
	case protocol.TypeBrowser:
		go a.answerBrowser(ctx, conn, msg)
	default:
		a.log.Warn("tipo de mensagem não esperado do relay", "tipo", msg.Type)
	}
}

func (a *Agent) logErr(what, id string, fn func() error) {
	if err := fn(); err != nil {
		a.log.Warn(what, "id", id, "erro", err)
	}
}

// answerSessionCommand executa criar/encerrar sessão e responde ao Relay.
func (a *Agent) answerSessionCommand(ctx context.Context, conn *websocket.Conn, msg protocol.ControlMessage) {
	cmdCtx, cancel := context.WithTimeout(ctx, commandTimeout)
	defer cancel()
	name, err := msg.Session, error(nil)
	switch msg.Type {
	case protocol.TypeCreateSession:
		name, err = a.sessions.Create(WithTrailers(cmdCtx, msg.Trailers), msg.Session, msg.Command, msg.Agent)
	case protocol.TypeSendInput:
		err = a.sessions.SendInput(cmdCtx, msg.Session, msg.Text)
	default:
		err = a.sessions.Kill(cmdCtx, msg.Session)
	}
	reply := protocol.NewReply(msg.RequestID, name, "")
	if err != nil {
		reply.Error = err.Error()
		reply.ErrorCode = errorCode(err)
		a.log.Warn("comando de sessão falhou", "tipo", msg.Type, "sessao", msg.Session, "erro", err)
	}
	if werr := wsjson.Write(ctx, conn, reply); werr != nil {
		a.log.Warn("falha ao responder ao relay", "erro", werr)
	}
	a.requestReport()
}

// answerSuggest digita um texto aceito pelo dono e diz o que houve com ele.
func (a *Agent) answerSuggest(ctx context.Context, conn *websocket.Conn, msg protocol.ControlMessage) {
	cmdCtx, cancel := context.WithTimeout(ctx, commandTimeout)
	defer cancel()
	reply := protocol.NewReply(msg.RequestID, msg.Session, "")
	delivery, err := a.sessions.Suggest(cmdCtx, Suggestion{Session: msg.Session, Born: msg.SessionCreatedAt, Text: msg.Text, LineEmpty: msg.LineEmpty})
	if reply.Delivery = delivery; err != nil {
		if reply.Error, reply.ErrorCode = err.Error(), errorCode(err); reply.ErrorCode == protocol.ErrCodeInternal {
			// Nada foi digitado, e o motivo pode trazer o texto (os argumentos do tmux).
			reply.Error, reply.ErrorCode = ErrAgentUnknown.Error(), protocol.ErrCodeAgentUnknown
		}
		a.log.Warn("texto aceito não foi digitado", "sessao", msg.Session, "motivo", reply.ErrorCode)
	}
	if err := wsjson.Write(ctx, conn, reply); err != nil {
		a.log.Warn("falha ao responder ao relay", "erro", err)
	}
	a.requestReport()
}

// errorCode traduz erros de sessão em códigos estáveis para o Relay.
func errorCode(err error) string {
	switch {
	case errors.Is(err, ErrSessionExists):
		return protocol.ErrCodeSessionExists
	case errors.Is(err, ErrSessionNotFound):
		return protocol.ErrCodeSessionNotFound
	case errors.Is(err, ErrInvalidSessionName), errors.Is(err, ErrNoAgentCommand), errors.Is(err, ErrAgentMissing):
		return protocol.ErrCodeInvalid
	case errors.Is(err, ErrAgentBusy):
		return protocol.ErrCodeAgentBusy
	case errors.Is(err, ErrAgentWaiting):
		return protocol.ErrCodeAgentWaiting
	case errors.Is(err, ErrAgentUnknown):
		return protocol.ErrCodeAgentUnknown
	case errors.Is(err, ErrDraft):
		return protocol.ErrCodeDraft
	default:
		return protocol.ErrCodeInternal
	}
}

// requestReport pede um relatório de sessões sem esperar o próximo ciclo.
func (a *Agent) requestReport() {
	select {
	case a.refresh <- struct{}{}:
	default:
	}
}

// reportSessions envia o estado das sessões e as portas abertas a cada ciclo,
// apenas quando muda.
func (a *Agent) reportSessions(ctx context.Context, conn *websocket.Conn) {
	ticker := time.NewTicker(a.cfg.ReportInterval)
	defer ticker.Stop()
	var last []byte
	for {
		last = a.sendReportIfChanged(ctx, conn, last)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		case <-a.refresh:
		}
	}
}

func (a *Agent) sendReportIfChanged(ctx context.Context, conn *websocket.Conn, last []byte) []byte {
	listCtx, cancel := context.WithTimeout(ctx, commandTimeout)
	sessions, err := a.sessions.List(listCtx)
	cancel()
	if err != nil {
		a.log.Warn("falha ao listar sessões", "erro", err)
		return last
	}
	report := protocol.NewSessions(sessions)
	report.Ports = a.cfg.Ports()
	encoded, err := json.Marshal(report)
	if err != nil || bytes.Equal(encoded, last) {
		return last
	}
	if err := wsjson.Write(ctx, conn, report); err != nil {
		return last
	}
	return encoded
}

// serveTerminal abre o fluxo de dados com o Relay e o liga a um novo terminal.
func (a *Agent) serveTerminal(ctx context.Context, msg protocol.ControlMessage) error {
	conn, err := a.dial(ctx, "/v1/agent/streams/"+msg.StreamID, dialTimeout)
	if err != nil {
		return err
	}
	defer conn.CloseNow()
	conn.SetReadLimit(streamReadLimit)

	if !a.sessionExists(ctx, msg.Session) {
		conn.Close(StatusSessionNotFound, "sessão não encontrada")
		return fmt.Errorf("%w: %s", ErrSessionNotFound, msg.Session)
	}
	term, err := a.spawner.Spawn(a.sessions.AttachCommand(msg.Session), msg.Cols, msg.Rows)
	if err != nil {
		conn.Close(websocket.StatusInternalError, "falha ao iniciar o terminal")
		return err
	}
	defer term.Close()

	// Quando o processo do terminal termina, fecha o fluxo de forma ordenada; isso
	// encerra a leitura abaixo. Cancelar o contexto derrubaria a conexão sem aviso.
	go func() {
		_ = copyTerminalToConn(ctx, term, conn)
		conn.Close(websocket.StatusNormalClosure, "")
	}()
	err = a.copyConnToTerminal(ctx, conn, term, msg.Session)
	if isExpectedEnd(err) {
		return nil
	}
	return err
}

// StatusSessionNotFound fecha o fluxo quando a sessão pedida não existe.
// O navegador trata como falha temporária: a sessão pode ter acabado de ser criada.
const StatusSessionNotFound websocket.StatusCode = protocol.StatusSessionNotFound

func (a *Agent) sessionExists(ctx context.Context, name string) bool {
	listCtx, cancel := context.WithTimeout(ctx, commandTimeout)
	defer cancel()
	sessions, err := a.sessions.List(listCtx)
	if err != nil {
		return false
	}
	for _, s := range sessions {
		if s.Name == name && !s.Background {
			return true
		}
	}
	return false
}

// copyTerminalToConn envia a saída do terminal em frames binários.
func copyTerminalToConn(ctx context.Context, term Terminal, conn *websocket.Conn) error {
	buf := make([]byte, readBufferSize)
	for {
		n, err := term.Read(buf)
		if n > 0 {
			if werr := conn.Write(ctx, websocket.MessageBinary, buf[:n]); werr != nil {
				return werr
			}
		}
		if err != nil {
			return err
		}
	}
}

// copyConnToTerminal aplica a entrada do navegador: frames binários viram
// teclas; frames de texto são mensagens de controle (redimensionamento).
func (a *Agent) copyConnToTerminal(ctx context.Context, conn *websocket.Conn, term Terminal, session string) error {
	for {
		typ, data, err := conn.Read(ctx)
		if err != nil {
			return err
		}
		if typ == websocket.MessageBinary {
			// Antes de escrever: não há tecla na linha que não esteja anotada.
			if a.cfg.OnInput != nil {
				a.cfg.OnInput(session, data)
			}
			if _, err := term.Write(data); err != nil {
				return err
			}
			continue
		}
		a.applyControl(data, term)
	}
}

func (a *Agent) applyControl(data []byte, term Terminal) {
	var ctl protocol.TerminalControl
	if err := json.Unmarshal(data, &ctl); err != nil {
		a.log.Warn("controle de terminal malformado", "erro", err)
		return
	}
	if err := ctl.Validate(); err != nil {
		a.log.Warn("controle de terminal inválido", "erro", err)
		return
	}
	if err := term.Resize(ctl.Cols, ctl.Rows); err != nil {
		a.log.Warn("falha ao redimensionar terminal", "erro", err)
	}
}

// dial abre um WebSocket autenticado com o Relay no caminho indicado.
func (a *Agent) dial(ctx context.Context, path string, limit time.Duration) (*websocket.Conn, error) {
	target, err := url.JoinPath(a.cfg.RelayURL, path)
	if err != nil {
		return nil, err
	}
	dialCtx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	header := http.Header{"Authorization": []string{"Bearer " + a.cfg.Identity.Token()}}
	conn, resp, err := websocket.Dial(dialCtx, target, &websocket.DialOptions{HTTPHeader: header, HTTPClient: a.client})
	if err != nil {
		if resp != nil && resp.StatusCode == http.StatusUnauthorized {
			a.cfg.Identity.Refused()
		}
		return nil, fmt.Errorf("conectando a %s: %w", path, err)
	}
	return conn, nil
}

// isExpectedEnd informa se o erro representa o fim normal de um terminal.
func isExpectedEnd(err error) bool {
	if err == nil || errors.Is(err, context.Canceled) {
		return true
	}
	switch websocket.CloseStatus(err) {
	case websocket.StatusNormalClosure, websocket.StatusGoingAway:
		return true
	}
	return false
}

// answerWorkspace responde o que mudou no workspace.
func (a *Agent) answerWorkspace(ctx context.Context, conn *websocket.Conn, msg protocol.ControlMessage) {
	reply := protocol.NewReply(msg.RequestID, "", "")
	if a.cfg.Workspace == nil {
		reply.Error, reply.ErrorCode = "esta sandbox não informa as mudanças", protocol.ErrCodeInvalid
	} else if data, err := a.cfg.Workspace(ctx, msg.Text); err != nil {
		reply.Error, reply.ErrorCode = err.Error(), protocol.ErrCodeInternal
		if errors.Is(err, ErrNotChanged) {
			reply.ErrorCode = protocol.ErrCodeSessionNotFound
		}
	} else {
		reply.Data = data
	}
	if err := wsjson.Write(ctx, conn, reply); err != nil {
		a.log.Warn("falha ao responder ao relay", "erro", err)
	}
}

// answerApplyProfile aplica o perfil de agora e diz se deu certo.
func (a *Agent) answerApplyProfile(ctx context.Context, conn *websocket.Conn, msg protocol.ControlMessage) {
	reply := protocol.NewReply(msg.RequestID, "", "")
	if a.cfg.ApplyProfile == nil {
		reply.Error, reply.ErrorCode = "esta sandbox não recebe perfis", protocol.ErrCodeInvalid
	} else if err := a.cfg.ApplyProfile(ctx); err != nil {
		reply.Error, reply.ErrorCode = err.Error(), protocol.ErrCodeInternal
	}
	if err := wsjson.Write(ctx, conn, reply); err != nil {
		a.log.Warn("falha ao responder ao relay", "erro", err)
	}
}

// answerBrowser executa a ação no navegador e responde com o que a página mostrou.
func (a *Agent) answerBrowser(ctx context.Context, conn *websocket.Conn, msg protocol.ControlMessage) {
	reply := protocol.NewReply(msg.RequestID, "", "")
	if a.cfg.Browser == nil {
		reply.Error, reply.ErrorCode = "esta sandbox não tem o navegador", protocol.ErrCodeInvalid
	} else if req, err := msg.Browser(); err != nil {
		reply.Error, reply.ErrorCode = err.Error(), protocol.ErrCodeInvalid
	} else if data, err := a.cfg.Browser(ctx, msg.Session, req); err != nil {
		reply.Error, reply.ErrorCode = err.Error(), protocol.ErrCodeInternal
		if refused, ok := errors.AsType[*browser.Error](err); ok {
			reply.ErrorCode = refused.Code
		}
	} else {
		reply.Data = data
	}
	if err := wsjson.Write(ctx, conn, reply); err != nil {
		a.log.Warn("falha ao responder ao relay", "erro", err)
	}
}

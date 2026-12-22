// Package api expõe a API HTTP do control plane, consumida pela interface web.
package api

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/access"
	"remote-agents/internal/controlplane/auth"
	"remote-agents/internal/controlplane/automation"
	"remote-agents/internal/controlplane/blueprints"
	"remote-agents/internal/controlplane/memory"
	"remote-agents/internal/controlplane/preview"
	"remote-agents/internal/controlplane/scm"
	"remote-agents/internal/controlplane/teams"
	"remote-agents/internal/controlplane/themes"
	"remote-agents/internal/httpwatch"
	"remote-agents/internal/ids"
	"remote-agents/internal/logging"
)

const (
	sessionCookie = "ra_session"
	oauthCookie   = "ra_oauth"
	// csrfHeader precisa estar em toda requisição que altera estado: um site
	// externo não consegue enviá-lo sem CORS, e a API não libera CORS.
	csrfHeader  = "X-Requested-With"
	maxBodySize = 64 << 10
	// requestIDHeader identifica o pedido na resposta e nos registros.
	requestIDHeader = logging.RequestIDHeader
)

// Config reúne as opções da API.
type Config struct {
	PublicURL      string   // URL da interface, para onde o login volta
	AllowedOrigins []string // Origins aceitos em WebSockets
	SecureCookies  bool     // cookies só por HTTPS (produção)
	// Preview atende os endereços das portas das sandboxes; nil desliga.
	Preview *preview.Proxy
	// Observe recebe cada pedido atendido, para as métricas; nil não mede.
	Observe httpwatch.Observer
}

// Relay é o que a API usa do Relay: repasse (terminal, anexos) e comandos de sessão.
type Relay interface {
	http.Handler
	cp.SessionCommands
}

// Services são os serviços do domínio que a API expõe.
type Services struct {
	Sandboxes  *cp.Service
	Blueprints *blueprints.Service
	Memories   *memory.Service
	Sessions   *access.Sessions
	Themes     *themes.Service
	Teams      *teams.Service
}

// Server agrupa as dependências dos handlers.
type Server struct {
	cfg        Config
	svc        *cp.Service
	blueprints *blueprints.Service
	memories   *memory.Service
	sessions   *access.Sessions
	themes     *themes.Service
	teams      *teams.Service
	auth       auth.Authenticator // nil se a instalação só tem login próprio
	logins     *LoginRoutes
	relay      Relay
	ext        []Extension
	// automation publica nas issues os comentários dos agentes; nil desliga a ferramenta.
	automation *automation.Service
	log        *slog.Logger
	now        func() time.Time
}

// Extension registra rotas adicionais (secrets, integrações, snapshots…).
type Extension interface {
	Register(mux *http.ServeMux, s *Server)
}

// New cria o servidor da API.
func New(cfg Config, services Services, authn auth.Authenticator, relay Relay, log *slog.Logger, ext ...Extension) *Server {
	return &Server{cfg: cfg, svc: services.Sandboxes, blueprints: services.Blueprints, memories: services.Memories, sessions: services.Sessions, themes: services.Themes, teams: services.Teams, auth: authn, relay: relay, ext: ext, log: log, now: time.Now}
}

// Handler devolve o roteador HTTP.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/healthz", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("ok")) })
	mux.HandleFunc("GET /api/auth/login", s.handleLogin)
	mux.HandleFunc("GET /api/auth/callback", s.handleCallback)
	mux.HandleFunc("POST /api/auth/logout", s.handleLogout)

	mux.Handle("GET /api/v1/me", s.User(s.handleMe))
	mux.Handle("GET /api/v1/blueprints", s.User(s.handleBlueprints))
	mux.Handle("GET /api/v1/sandboxes", s.User(s.handleListSandboxes))
	mux.Handle("POST /api/v1/sandboxes", s.User(s.handleCreateSandbox))
	mux.Handle("GET /api/v1/sandboxes/{id}", s.User(s.handleGetSandbox))
	mux.Handle("GET /api/v1/sandboxes/{id}/changes", s.User(s.handleChanges))
	mux.Handle("PATCH /api/v1/sandboxes/{id}", s.User(s.handlePatchSandbox))
	mux.Handle("POST /api/v1/sandboxes/{id}/suspend", s.User(s.handleSuspend))
	mux.Handle("POST /api/v1/sandboxes/{id}/resume", s.User(s.handleResume))
	mux.Handle("DELETE /api/v1/sandboxes/{id}", s.User(s.handleDelete))
	mux.Handle("POST /api/v1/sandboxes/{id}/blueprints", s.User(s.handleSaveBlueprint))
	mux.Handle("POST /api/v1/sandboxes/{id}/merge-requests", s.User(s.handleOpenMergeRequest))
	mux.Handle("POST /api/v1/sandboxes/{id}/previews", s.User(s.handlePreview))
	mux.HandleFunc("GET /api/v1/sandboxes/{id}/previews/{port}", s.handleOpenPreview)
	mux.Handle("DELETE /api/v1/blueprints/{id}", s.User(s.handleDeleteBlueprint))
	mux.Handle("GET /api/v1/blueprints/{id}", s.User(s.handleBlueprintDetail))
	mux.Handle("PUT /api/v1/blueprints/{id}", s.User(s.handleUpdateBlueprint))
	mux.Handle("POST /api/v1/blueprints/{id}/duplicate", s.User(s.handleDuplicateBlueprint))
	mux.Handle("DELETE /api/v1/blueprints/{id}/versions", s.User(s.handleRestoreBlueprint))
	mux.Handle("GET /api/v1/blueprint-proposals", s.User(s.handleListProposals))
	mux.Handle("POST /api/v1/blueprint-proposals/{id}/approve", s.User(s.handleApproveProposal))
	mux.Handle("DELETE /api/v1/blueprint-proposals/{id}", s.User(s.handleRejectProposal))
	s.memoryRoutes(mux)
	s.limitRoutes(mux)
	s.teamRoutes(mux)
	s.agentRoutes(mux)
	mux.Handle("GET /api/v1/audit", s.User(s.Allowed(cp.ReadAudit, s.handleAudit)))

	// Rotas atendidas pelo Relay, depois de conferir usuário e posse da sandbox.
	// Criar sessão não é repassado: o control plane escolhe o agente do blueprint.
	mux.Handle("POST /api/v1/sandboxes/{id}/sessions", s.User(s.handleCreateSession))
	mux.Handle("DELETE /api/v1/sandboxes/{id}/sessions/{name}", s.User(s.relayed("session.kill")))
	mux.Handle("GET /api/v1/sandboxes/{id}/sessions/{name}/terminal", s.User(s.relayed("")))
	mux.Handle("POST /api/v1/sandboxes/{id}/uploads", s.User(s.relayed("attachment.upload")))

	// Sem isto, um endereço errado responderia texto puro.
	mux.HandleFunc("/api/", func(w http.ResponseWriter, _ *http.Request) { writeDomainError(w, cp.ErrNotFound) })
	for _, e := range s.ext {
		e.Register(mux, s)
	}
	api := s.securityHeaders(httpwatch.Watch(mux, s.log, s.cfg.Observe))
	if !s.cfg.Preview.Enabled() {
		return logging.Identify(api)
	}
	// Os endereços de preview são de outro host: nada da API responde neles.
	// Eles também ficam fora das medidas: o resultado é o do programa da pessoa.
	return logging.Identify(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.cfg.Preview.Matches(r.Host) {
			s.cfg.Preview.ServeHTTP(w, r)
			return
		}
		api.ServeHTTP(w, r)
	}))
}

// securityHeaders aplica cabeçalhos defensivos a todas as respostas.
func (s *Server) securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "same-origin")
		h.Set("Cache-Control", "no-store")
		h.Set(requestIDHeader, logging.RequestID(r.Context()))
		next.ServeHTTP(w, r)
	})
}

type ctxKey struct{}

// UserFrom devolve o usuário autenticado da requisição.
func UserFrom(r *http.Request) cp.User {
	u, _ := r.Context().Value(ctxKey{}).(cp.User)
	return u
}

// User exige sessão válida e, em métodos que alteram estado, o cabeçalho anti-CSRF.
func (s *Server) User(next http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, err := r.Cookie(sessionCookie); err != nil {
			writeError(w, http.StatusUnauthorized, "unauthenticated", "faça login para continuar")
			return
		}
		user, ok := s.sessionUser(r)
		if !ok {
			writeError(w, http.StatusUnauthorized, "unauthenticated", "sessão expirada; faça login de novo")
			return
		}
		if !safeMethod(r.Method) && r.Header.Get(csrfHeader) == "" {
			writeError(w, http.StatusForbidden, "csrf", "requisição sem o cabeçalho "+csrfHeader)
			return
		}
		if isWebSocket(r) && !s.allowedOrigin(r.Header.Get("Origin")) {
			writeError(w, http.StatusForbidden, "origin", "origem não permitida")
			return
		}
		next(w, r.WithContext(context.WithValue(r.Context(), ctxKey{}, user)))
	})
}

// sessionUser devolve a pessoa da sessão do pedido, se houver uma válida.
func (s *Server) sessionUser(r *http.Request) (cp.User, bool) {
	c, err := r.Cookie(sessionCookie)
	if err != nil {
		return cp.User{}, false
	}
	user, err := s.sessions.User(r.Context(), c.Value)
	return user, err == nil
}

func safeMethod(m string) bool { return m == http.MethodGet || m == http.MethodHead }

func isWebSocket(r *http.Request) bool {
	return strings.EqualFold(r.Header.Get("Upgrade"), "websocket")
}

func (s *Server) allowedOrigin(origin string) bool {
	return slices.Contains(s.cfg.AllowedOrigins, origin)
}

// Allowed restringe o handler a quem pode fazer a ação na organização.
func (s *Server) Allowed(action cp.Action, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !cp.Can(UserFrom(r), action, cp.OrgWide) {
			writeError(w, http.StatusForbidden, "forbidden", "o seu papel não permite esta ação")
			return
		}
		next(w, r)
	}
}

func (s *Server) setCookie(w http.ResponseWriter, name, value string, maxAge time.Duration) {
	http.SetCookie(w, &http.Cookie{
		Name: name, Value: value, Path: "/", HttpOnly: true, Secure: s.cfg.SecureCookies,
		SameSite: http.SameSiteLaxMode, MaxAge: int(maxAge.Seconds()),
	})
}

// authenticator devolve o login pedido; id vazio é o definido na instalação.
func (s *Server) authenticator(ctx context.Context, id string) (auth.Authenticator, error) {
	if id == "" && s.auth != nil {
		return s.auth, nil
	}
	if s.logins == nil || id == "" {
		return nil, cp.ErrNotFound
	}
	return s.logins.authenticator(ctx, id)
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("provider")
	authn, err := s.authenticator(r.Context(), id)
	if err != nil {
		s.log.WarnContext(r.Context(), "login indisponível", "provedor", id, "erro", err)
		s.loginFailed(w, r, "unavailable")
		return
	}
	state, nonce := ids.Hex(32), ids.Hex(32)
	s.setCookie(w, oauthCookie, state+"."+nonce+"."+id, 10*time.Minute)
	http.Redirect(w, r, authn.AuthCodeURL(state, nonce), http.StatusFound)
}

func (s *Server) handleCallback(w http.ResponseWriter, r *http.Request) {
	c, err := r.Cookie(oauthCookie)
	parts := strings.Split(valueOf(c, err), ".")
	if len(parts) != 3 || parts[0] == "" || r.URL.Query().Get("state") != parts[0] {
		s.loginFailed(w, r, "expired")
		return
	}
	s.setCookie(w, oauthCookie, "", -1)
	authn, err := s.authenticator(r.Context(), parts[2])
	var id auth.Identity
	if err == nil {
		id, err = authn.Exchange(r.Context(), r.URL.Query().Get("code"), parts[1])
	}
	if err != nil {
		s.log.WarnContext(r.Context(), "login recusado", "provedor", parts[2], "erro", err)
		code := "failed"
		if errors.Is(err, auth.ErrNotAllowed) {
			code = "not_allowed"
		}
		s.loginFailed(w, r, code)
		return
	}
	user, err := s.sessions.SignIn(r.Context(), id.Subject, id.Email, id.Name, id.Role)
	if errors.Is(err, cp.ErrForbidden) {
		s.loginFailed(w, r, "not_allowed")
		return
	}
	if err != nil {
		writeDomainError(w, err)
		return
	}
	if err := s.startSession(w, r, user); err != nil {
		writeDomainError(w, err)
		return
	}
	http.Redirect(w, r, s.cfg.PublicURL, http.StatusFound)
}

// startSession registra o login e entrega o cookie da sessão.
func (s *Server) startSession(w http.ResponseWriter, r *http.Request, user cp.User) error {
	token, err := s.sessions.Start(r.Context(), user)
	if err != nil {
		return err
	}
	s.setCookie(w, sessionCookie, token, access.SessionTTL)
	return nil
}

func valueOf(c *http.Cookie, err error) string {
	if err != nil {
		return ""
	}
	return c.Value
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get(csrfHeader) == "" {
		writeError(w, http.StatusForbidden, "csrf", "requisição sem o cabeçalho "+csrfHeader)
		return
	}
	logoutURL := ""
	if c, err := r.Cookie(sessionCookie); err == nil {
		// Só quem entrou pelo SSO da instalação tem sessão a encerrar nele.
		user, err := s.sessions.User(r.Context(), c.Value)
		if s.auth != nil && (err != nil || toPersonView(user).Origin == "sso") {
			logoutURL = s.auth.LogoutURL(s.cfg.PublicURL)
		}
		_ = s.sessions.End(r.Context(), c.Value)
	}
	s.setCookie(w, sessionCookie, "", -1)
	writeJSON(w, http.StatusOK, map[string]string{"logoutUrl": logoutURL})
}

func (s *Server) handleMe(w http.ResponseWriter, r *http.Request) {
	user := UserFrom(r)
	writeJSON(w, http.StatusOK, struct {
		cp.User
		Local bool `json:"local"` // conta com senha da própria plataforma
		// Can são as ações da organização; as de cada recurso vêm com ele.
		Can   []cp.Action `json:"can"`
		Teams []myTeam    `json:"teams"`
	}{user, user.IsLocal(), cp.OrgActions(user), myTeams(user)})
}

// myTeam é um time de quem está usando a plataforma.
type myTeam struct {
	ID   string      `json:"id"`
	Name string      `json:"name"`
	Role cp.TeamRole `json:"role"`
	Can  []cp.Action `json:"can"`
}

func myTeams(user cp.User) []myTeam {
	out := make([]myTeam, 0, len(user.Teams))
	for _, m := range user.Teams {
		out = append(out, myTeam{m.TeamID, m.Name, m.Role, cp.Allowed(user, "team:", cp.Resource{TeamID: m.TeamID})})
	}
	return out
}

// blueprintView é o blueprint com o que quem pediu pode fazer nele.
type blueprintView struct {
	cp.Blueprint
	Can []cp.Action `json:"can"`
}

func (s *Server) handleBlueprints(w http.ResponseWriter, r *http.Request) {
	list, err := s.blueprints.ForUser(r.Context(), UserFrom(r))
	if err != nil {
		writeDomainError(w, err)
		return
	}
	items := make([]blueprintView, 0, len(list))
	for _, b := range list {
		items = append(items, blueprintView{b, cp.Allowed(UserFrom(r), "blueprint:", b.Resource())})
	}
	writeList(w, r, blueprintList, items)
}

func (s *Server) handleSaveBlueprint(w http.ResponseWriter, r *http.Request) {
	var req blueprints.SaveRequest
	if !DecodeJSON(w, r, &req) {
		return
	}
	bp, err := s.blueprints.Save(r.Context(), UserFrom(r), r.PathValue("id"), req)
	if err != nil {
		s.log.WarnContext(r.Context(), "blueprint não salvo", "sandbox", r.PathValue("id"), "erro", err)
		writeDomainError(w, err)
		return
	}
	writeCreated(w, http.StatusCreated, "/api/v1/blueprints/"+bp.ID, bp)
}

func (s *Server) handleDeleteBlueprint(w http.ResponseWriter, r *http.Request) {
	if err := s.blueprints.Delete(r.Context(), UserFrom(r), r.PathValue("id")); err != nil {
		writeDomainError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleListSandboxes(w http.ResponseWriter, r *http.Request) {
	list, err := s.svc.List(r.Context(), UserFrom(r))
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeList(w, r, sandboxList, list)
}

// DecodeJSON lê o corpo JSON com limite de tamanho e campos desconhecidos recusados.
func DecodeJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBodySize))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		writeErrorDetails(w, bodyError(err))
		return false
	}
	return true
}

// bodyError diz qual campo do corpo foi recusado.
func bodyError(err error) *apiError {
	refused := &apiError{http.StatusBadRequest, "invalid_request", "corpo JSON inválido", nil}
	var wrongType *json.UnmarshalTypeError
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		return &apiError{http.StatusRequestEntityTooLarge, "too_large", "o corpo do pedido é grande demais", nil}
	}
	if errors.As(err, &wrongType) && wrongType.Field != "" {
		refused.details = []errorItem{{Field: wrongType.Field, Location: "body", Message: "tipo inválido"}}
	}
	// O pacote json não tem um erro próprio para campo desconhecido.
	if field, ok := strings.CutPrefix(err.Error(), "json: unknown field "); ok {
		refused.details = []errorItem{{Field: strings.Trim(field, `"`), Location: "body", Message: "campo desconhecido"}}
	}
	return refused
}

func (s *Server) handleCreateSandbox(w http.ResponseWriter, r *http.Request) {
	var req cp.CreateSandboxRequest
	if !DecodeJSON(w, r, &req) {
		return
	}
	sb, err := s.svc.CreateSandbox(r.Context(), UserFrom(r), req)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeCreated(w, http.StatusAccepted, "/api/v1/sandboxes/"+sb.ID, sb)
}

func (s *Server) handleSuspend(w http.ResponseWriter, r *http.Request) {
	s.respondState(w)(s.svc.Suspend(r.Context(), UserFrom(r), r.PathValue("id")))
}

func (s *Server) handleResume(w http.ResponseWriter, r *http.Request) {
	s.respondState(w)(s.svc.Resume(r.Context(), UserFrom(r), r.PathValue("id")))
}

func (s *Server) respondState(w http.ResponseWriter) func(cp.Sandbox, error) {
	return func(sb cp.Sandbox, err error) {
		if err != nil {
			writeDomainError(w, err)
			return
		}
		writeJSON(w, http.StatusAccepted, sb)
	}
}

func (s *Server) handleDelete(w http.ResponseWriter, r *http.Request) {
	if err := s.svc.Delete(r.Context(), UserFrom(r), r.PathValue("id")); err != nil {
		writeDomainError(w, err)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

func (s *Server) handleAudit(w http.ResponseWriter, r *http.Request) {
	writePage(w, r, auditList,
		func(q cp.PageQuery) ([]cp.AuditEntry, error) { return s.svc.PageAudit(r.Context(), UserFrom(r), q) },
		func(e cp.AuditEntry) cp.Position { return cp.Position{At: e.At, ID: e.ID} })
}

// handleOpenMergeRequest abre um MR ou PR com a conta de quem pediu.
func (s *Server) handleOpenMergeRequest(w http.ResponseWriter, r *http.Request) {
	var req scm.MergeRequest
	if !DecodeJSON(w, r, &req) {
		return
	}
	user := UserFrom(r)
	sb, err := s.svc.Get(r.Context(), user, cp.OpenSandbox, r.PathValue("id"))
	if err != nil {
		writeDomainError(w, err)
		return
	}
	mr, err := s.svc.OpenMergeRequest(r.Context(), user, sb, req)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, mr)
}

// runningSandbox devolve a sandbox se a pessoa puder fazer a ação nela e ela
// estiver rodando.
func (s *Server) runningSandbox(w http.ResponseWriter, r *http.Request, action cp.Action) (cp.Sandbox, bool) {
	sb, err := s.svc.Get(r.Context(), UserFrom(r), action, r.PathValue("id"))
	if err != nil {
		writeDomainError(w, err)
		return cp.Sandbox{}, false
	}
	if sb.State != cp.StateRunning {
		writeError(w, http.StatusConflict, "not_running", "a sandbox não está rodando")
		return cp.Sandbox{}, false
	}
	return sb, true
}

// handleCreateSession abre uma sessão com o agente do blueprint. O corpo só
// aceita o nome: o comando nunca vem do navegador (sem shell na sandbox).
func (s *Server) handleCreateSession(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name string `json:"name"`
		// Agent é o id de um agente homologado; vazio, vale o padrão.
		Agent string `json:"agent"`
	}
	if !DecodeJSON(w, r, &req) {
		return
	}
	sb, ok := s.runningSandbox(w, r, cp.OpenSandbox)
	if !ok {
		return
	}
	cmd, err := s.svc.SessionCommand(r.Context(), sb, req.Name, req.Agent)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	name, err := s.relay.CreateSession(r.Context(), sb.ID, req.Name, cmd)
	if err != nil {
		writeError(w, http.StatusBadGateway, "agent_error", err.Error())
		return
	}
	s.svc.Audit(r.Context(), UserFrom(r), "session.create", sb.ID, name)
	writeJSON(w, http.StatusCreated, map[string]string{"name": name})
}

// relayed confere a posse da sandbox, registra a ação e repassa ao Relay.
func (s *Server) relayed(action string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		user := UserFrom(r)
		sb, ok := s.runningSandbox(w, r, cp.OpenSandbox)
		if !ok {
			return
		}
		if action != "" {
			detail := r.PathValue("name")
			if name := r.URL.Query().Get("name"); name != "" {
				detail = name
			}
			s.svc.Audit(r.Context(), user, action, sb.ID, detail)
		}
		s.relay.ServeHTTP(w, r)
	}
}

// ErrNoRelay é devolvido quando o Relay não está configurado.
var ErrNoRelay = errors.New("relay não configurado")

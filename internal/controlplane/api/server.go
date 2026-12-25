// Package api expõe a API HTTP do control plane, consumida pela interface web.
package api

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/access"
	"remote-agents/internal/controlplane/auth"
	"remote-agents/internal/controlplane/authorship"
	"remote-agents/internal/controlplane/automation"
	"remote-agents/internal/controlplane/blueprints"
	"remote-agents/internal/controlplane/editor"
	"remote-agents/internal/controlplane/memory"
	"remote-agents/internal/controlplane/preview"
	"remote-agents/internal/controlplane/profiles"
	"remote-agents/internal/controlplane/recordings"
	"remote-agents/internal/controlplane/scim"
	"remote-agents/internal/controlplane/scm"
	"remote-agents/internal/controlplane/sharing"
	"remote-agents/internal/controlplane/splits"
	"remote-agents/internal/controlplane/teams"
	"remote-agents/internal/controlplane/themes"
	"remote-agents/internal/controlplane/tokens"
	"remote-agents/internal/controlplane/webcookie"
	"remote-agents/internal/controlplane/webeditor"
	"remote-agents/internal/controlplane/webhooks"
	"remote-agents/internal/httpwatch"
	"remote-agents/internal/ids"
	"remote-agents/internal/logging"
	"remote-agents/internal/protocol"
)

const (
	// csrfHeader precisa estar em toda requisição que altera estado: um site
	// externo não consegue enviá-lo sem CORS, e a API não libera CORS.
	csrfHeader  = "X-Requested-With"
	maxBodySize = 64 << 10
	// requestIDHeader identifica o pedido na resposta e nos registros.
	requestIDHeader = logging.RequestIDHeader
)

// Config reúne as opções da API.
type Config struct {
	// GitTransport leva o git das sandboxes aos servidores de código; nil é o padrão.
	GitTransport   http.RoundTripper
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
	// Watch abre a tela de uma sessão para quem só pode ver.
	Watch(ctx context.Context, sandboxID, session string) (*websocket.Conn, error)
	// Drive abre a de quem conduz a sessão; ver relayclient.
	Drive(ctx context.Context, sandboxID, session, control, driver string) (*websocket.Conn, error)
}

// Services são os serviços do domínio que a API expõe.
type Services struct {
	Sandboxes  *cp.Service
	Blueprints *blueprints.Service
	Memories   *memory.Service
	Profiles   *profiles.Service
	Sessions   *access.Sessions
	// Groups liga os grupos dos provedores de login aos times.
	Groups *access.Groups
	// Directory atende o SCIM dos provedores de login.
	Directory *scim.Service
	Themes    *themes.Service
	Teams     *teams.Service
	Tokens    *tokens.Service
	Webhooks  *webhooks.Service
	Sharing   *sharing.Service
	// Recordings grava as sessões e mostra as gravações.
	Recordings *recordings.Service
	Editor     *editor.Service
	WebEditor  *webeditor.Service
	Splits     *splits.Service
}

// Server agrupa as dependências dos handlers.
type Server struct {
	cfg        Config
	svc        *cp.Service
	blueprints *blueprints.Service
	memories   *memory.Service
	profiles   *profiles.Service
	sessions   *access.Sessions
	groups     *access.Groups
	directory  *scim.Service
	themes     *themes.Service
	teams      *teams.Service
	tokens     *tokens.Service
	webhooks   *webhooks.Service
	sharing    *sharing.Service
	recordings *recordings.Service
	editor     *editor.Service
	webEditor  *webeditor.Service
	splits     *splits.Service
	auth       auth.Authenticator // nil se a instalação só tem login próprio
	logins     *LoginRoutes
	relay      Relay
	ext        []Extension
	// automation publica nas issues os comentários dos agentes; nil desliga a ferramenta.
	automation *automation.Service
	log        *slog.Logger
	now        func() time.Time
	table      []route // as rotas de /api/v1, para a especificação
	spec       func() ([]byte, error)
}

// Extension registra rotas adicionais (secrets, integrações, snapshots…).
type Extension interface {
	Register(mux *http.ServeMux, s *Server)
}

// New cria o servidor da API.
func New(cfg Config, services Services, authn auth.Authenticator, relay Relay, log *slog.Logger, ext ...Extension) *Server {
	s := &Server{cfg: cfg, svc: services.Sandboxes, blueprints: services.Blueprints, memories: services.Memories, profiles: services.Profiles, sessions: services.Sessions, groups: services.Groups, directory: services.Directory, themes: services.Themes, teams: services.Teams, tokens: services.Tokens, webhooks: services.Webhooks, sharing: services.Sharing, recordings: services.Recordings, editor: services.Editor, webEditor: services.WebEditor, splits: services.Splits, auth: authn, relay: relay, ext: ext, log: log, now: time.Now}
	if cfg.Preview != nil {
		cfg.Preview.UseGuests(s.previewGuest)
	}
	return s
}

// Handler devolve o roteador HTTP.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/healthz", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("ok")) })
	mux.HandleFunc("GET /api/auth/login", s.handleLogin)
	mux.HandleFunc("GET /api/auth/callback", s.handleCallback)
	mux.HandleFunc("POST /api/auth/logout", s.handleLogout)

	s.table = nil
	s.spec = sync.OnceValues(func() ([]byte, error) { return openAPI(s.table) })
	s.sandboxRoutes(mux)
	s.printRoutes(mux)
	s.shareRoutes(mux)
	s.recordingRoutes(mux)
	s.editorRoutes(mux)
	s.webEditorRoutes(mux)
	s.handoffRoutes(mux)
	s.splitRoutes(mux)
	s.blueprintRoutes(mux)
	s.upkeepRoutes(mux)
	s.memoryRoutes(mux)
	s.profileRoutes(mux)
	s.playbookRoutes(mux)
	s.limitRoutes(mux)
	s.teamRoutes(mux)
	s.agentRoutes(mux)
	s.agentLoginRoutes(mux)
	s.tokenRoutes(mux)
	s.scimRoutes(mux)
	s.usageRoutes(mux)
	s.budgetRoutes(mux)
	s.eventHookRoutes(mux)
	s.retentionRoutes(mux)
	s.auditRoutes(mux)
	s.routes(mux,
		route{pattern: "GET /api/v1/me", summary: "Quem está usando a plataforma", handler: s.handleMe, out: meView{}},
		route{
			pattern: "GET /api/v1/openapi.json", summary: "Esta especificação", handler: s.handleOpenAPI,
			anyToken: true, out: map[string]any{},
		},
	)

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

type (
	ctxKey      struct{}
	loginCtxKey struct{}
)

// UserFrom devolve o usuário autenticado da requisição.
func UserFrom(r *http.Request) cp.User {
	u, _ := r.Context().Value(ctxKey{}).(cp.User)
	return u
}

// loginFrom devolve o login do pedido; vazio, se quem o fez foi um token de API.
func loginFrom(r *http.Request) cp.WebLogin {
	l, _ := r.Context().Value(loginCtxKey{}).(cp.WebLogin)
	return l
}

// User exige sessão válida e, em métodos que alteram estado, o cabeçalho
// anti-CSRF. Um token de API não entra aqui: quem o aceita é userOrToken.
func (s *Server) User(next http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.refusedToken(w, r) {
			return
		}
		if s.loginToken(r) == "" {
			w.Header().Set("WWW-Authenticate", `Bearer realm="api"`)
			writeError(w, http.StatusUnauthorized, "unauthenticated", "faça login para continuar")
			return
		}
		user, login, err := s.sessionLogin(r)
		if errors.Is(err, cp.ErrLoginEnded) {
			writeError(w, http.StatusUnauthorized, "unauthenticated", "sessão expirada; faça login de novo")
			return
		}
		if err != nil { // sem o banco não se sabe: um 401 tiraria a pessoa da tela
			writeDomainError(w, err)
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
		next(w, withUser(r.WithContext(context.WithValue(r.Context(), loginCtxKey{}, login)), user))
	})
}

// refusedToken responde a quem usou um token de API numa rota que não o aceita.
func (s *Server) refusedToken(w http.ResponseWriter, r *http.Request) bool {
	token, ok := platformToken(r)
	if !ok {
		return false
	}
	if _, ok := s.tokenUser(w, r, token); ok {
		writeError(w, http.StatusForbidden, "token_not_allowed", "esta rota não aceita token de API; use a interface")
	}
	return true
}

// sessionLogin devolve a pessoa e o login do pedido; cp.ErrLoginEnded, se ele não tem um
// que valha.
func (s *Server) sessionLogin(r *http.Request) (cp.User, cp.WebLogin, error) {
	login := s.loginToken(r)
	if _, token := platformToken(r); login == "" || token {
		return cp.User{}, cp.WebLogin{}, cp.ErrLoginEnded
	}
	user, found, err := s.sessions.Find(r.Context(), login)
	if errors.Is(err, cp.ErrNotFound) {
		err = cp.ErrLoginEnded
	}
	return user, found, err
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

// setCookie grava um dos cookies de webcookie.
func (s *Server) setCookie(w http.ResponseWriter, name, value string, maxAge time.Duration) {
	http.SetCookie(w, &http.Cookie{
		Name: webcookie.Name(name, s.cfg.SecureCookies), Value: value, Path: "/", HttpOnly: true, Secure: s.cfg.SecureCookies,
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
	var groups bool
	if err == nil {
		groups, err = s.groups.Wanted(r.Context(), cmp.Or(id, cp.SSOProvider))
	}
	if err != nil {
		s.log.WarnContext(r.Context(), "login indisponível", "provedor", id, "erro", err)
		s.loginFailed(w, r, "unavailable")
		return
	}
	state, nonce := ids.Hex(32), ids.Hex(32)
	s.setCookie(w, webcookie.OAuth, state+"."+nonce+"."+id, 10*time.Minute)
	http.Redirect(w, r, authn.AuthCodeURL(state, nonce, groups), http.StatusFound)
}

func (s *Server) handleCallback(w http.ResponseWriter, r *http.Request) {
	parts := strings.Split(s.cookie(r, webcookie.OAuth), ".")
	if len(parts) != 3 || parts[0] == "" || r.URL.Query().Get("state") != parts[0] {
		s.loginFailed(w, r, "expired")
		return
	}
	s.setCookie(w, webcookie.OAuth, "", -1)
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
		} else if errors.Is(err, auth.ErrSecondFactor) {
			code = "second_factor"
		}
		s.loginFailed(w, r, code)
		return
	}
	groups, err := s.groups.Read(r.Context(), cmp.Or(parts[2], cp.SSOProvider), id.Claims)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	user, err := s.sessions.SignIn(r.Context(), id.Subject, id.Email, id.Name, groups.Role(id.Role))
	if user.ID != "" && (err == nil || errors.Is(err, cp.ErrForbidden)) {
		// Também para quem está bloqueada: é o login que prova de quem é a conta.
		if user, err = s.directory.Met(r.Context(), user, id.Claims); err == nil && (user.Disabled || user.ID == "") {
			err = cp.ErrForbidden
		}
	}
	if err == nil {
		// Antes de o login valer: quem saiu de um grupo não entra ainda com o time dele.
		err = s.groups.Follow(r.Context(), user, groups)
	}
	if errors.Is(err, cp.ErrForbidden) {
		s.loginFailed(w, r, "not_allowed")
		return
	}
	if err != nil {
		writeDomainError(w, err)
		return
	}
	if err := s.startSession(w, r, user, false); err != nil {
		writeDomainError(w, err)
		return
	}
	http.Redirect(w, r, s.cfg.PublicURL, http.StatusFound)
}

// startSession registra o login e entrega o cookie da sessão. proven diz que a pessoa provou
// o segundo fator.
func (s *Server) startSession(w http.ResponseWriter, r *http.Request, user cp.User, proven bool) error {
	token, ttl, err := s.sessions.Start(r.Context(), user, proven, r.UserAgent(), s.loginToken(r))
	if err != nil {
		return err
	}
	s.setCookie(w, webcookie.Session, token, ttl)
	s.endOldLogin(w, r)
	return nil
}

// endOldLogin encerra o login guardado no cookie sem o prefixo, de antes de ele existir. Um
// preview vizinho pode ter plantado esse cookie: ele nunca serve para entrar.
func (s *Server) endOldLogin(w http.ResponseWriter, r *http.Request) {
	old := r.CookiesNamed(webcookie.Session)
	if !s.cfg.SecureCookies || len(old) == 0 {
		return
	}
	for _, c := range old {
		if err := s.sessions.End(r.Context(), c.Value); err != nil {
			s.log.WarnContext(r.Context(), "login antigo não encerrado: acaba no prazo dele", "erro", err)
		}
	}
	http.SetCookie(w, &http.Cookie{Name: webcookie.Session, Path: "/", HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode, MaxAge: -1})
}

// cookie é o valor de um dos cookies de webcookie; vazio, o pedido não o tem.
func (s *Server) cookie(r *http.Request, name string) string {
	c, err := r.Cookie(webcookie.Name(name, s.cfg.SecureCookies))
	if err != nil {
		return ""
	}
	return c.Value
}

// loggedOut é a resposta de quem saiu.
type loggedOut struct {
	// LogoutURL é onde sair também do provedor; vazio, não há sessão a encerrar nele.
	LogoutURL string `json:"logoutUrl"`
}

// logoutURL é onde sair do provedor, para esta pessoa.
func (s *Server) logoutURL(user cp.User) string {
	// Só quem entrou pelo SSO da instalação tem sessão a encerrar nele.
	if s.auth == nil || toPersonView(user).Origin != "sso" {
		return ""
	}
	return s.auth.LogoutURL(s.cfg.PublicURL)
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get(csrfHeader) == "" {
		writeError(w, http.StatusForbidden, "csrf", "requisição sem o cabeçalho "+csrfHeader)
		return
	}
	out := loggedOut{}
	if token := s.loginToken(r); token != "" {
		if user, err := s.sessions.User(r.Context(), token); err == nil {
			out.LogoutURL = s.logoutURL(user)
		} else if s.auth != nil { // sem saber quem era, sai do provedor também
			out.LogoutURL = s.auth.LogoutURL(s.cfg.PublicURL)
		}
		if err := s.sessions.End(r.Context(), token); err != nil {
			writeDomainError(w, err) // o login continua valendo: dizer que saiu seria mentira
			return
		}
	}
	s.setCookie(w, webcookie.Session, "", -1)
	writeJSON(w, http.StatusOK, out)
}

// meView é a pessoa que está usando a plataforma.
type meView struct {
	cp.User
	Local bool `json:"local"` // conta com senha da própria plataforma
	// Can são as ações da organização; as de cada recurso vêm com ele.
	Can   []cp.Action `json:"can"`
	Teams []myTeam    `json:"teams"`
}

func (s *Server) handleMe(w http.ResponseWriter, r *http.Request) {
	user := UserFrom(r)
	writeJSON(w, http.StatusOK, meView{user, user.IsLocal(), cp.OrgActions(user), myTeams(user)})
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
	// Blocked é por que as regras impedem abrir sandboxes dele.
	Blocked string `json:"blocked,omitempty"`
	// Attention é o que a manutenção espera de quem edita: rejected ou paused.
	Attention string `json:"attention,omitempty"`
}

func (s *Server) handleBlueprints(w http.ResponseWriter, r *http.Request) {
	list, err := s.blueprints.ForUser(r.Context(), UserFrom(r))
	if err != nil {
		writeDomainError(w, err)
		return
	}
	blocked, err := s.blueprints.Blocked(r.Context(), list)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	attention, err := s.blueprints.Attention(r.Context(), UserFrom(r), list)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	items := make([]blueprintView, 0, len(list))
	for _, b := range list {
		items = append(items, blueprintView{b, cp.Allowed(UserFrom(r), "blueprint:", b.Resource()), blocked[b.ID], attention[b.ID]})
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
	return decodeLimited(w, r, v, maxBodySize)
}

// decodeLimited é DecodeJSON para um corpo de outro tamanho.
func decodeLimited(w http.ResponseWriter, r *http.Request, v any, limit int64) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, limit))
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
	if errors.Is(err, cp.ErrInvalidInput) { // o próprio tipo conferiu o que leu
		return &apiError{http.StatusUnprocessableEntity, "validation_failed", err.Error(), nil}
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

// newSandboxRequest é o pedido de uma sandbox, com o playbook de onde o texto saiu.
type newSandboxRequest struct {
	cp.CreateSandboxRequest
	// PlaybookID conta o uso e traz o agente sugerido: o que vale é o texto de prompt.
	PlaybookID string `json:"playbookId,omitempty"`
}

// usablePlaybook é o playbook que a pessoa diz ter usado, se puder usá-lo; vazio, sem id.
func (s *Server) usablePlaybook(r *http.Request, id, teamID string) (cp.Playbook, error) {
	if id == "" {
		return cp.Playbook{}, nil
	}
	return s.profiles.Playbook(r.Context(), UserFrom(r), id, 0, teamID)
}

func (s *Server) countPlaybook(r *http.Request, id string) {
	if id != "" {
		s.profiles.CountUse(r.Context(), id)
	}
}

func (s *Server) handleCreateSandbox(w http.ResponseWriter, r *http.Request) {
	var req newSandboxRequest
	if !DecodeJSON(w, r, &req) {
		return
	}
	p, err := s.usablePlaybook(r, req.PlaybookID, req.TeamID)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	req.PromptAgent = p.Agent
	sb, err := s.svc.CreateSandbox(r.Context(), UserFrom(r), req.CreateSandboxRequest)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	s.countPlaybook(r, req.PlaybookID)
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
	if s.automation != nil {
		s.automation.ChangeOpened(r.Context(), sb.ID, mr, req.SourceBranch)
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

// newSession é o pedido de uma sessão. O comando nunca vem de quem chama.
type newSession struct {
	Name string `json:"name"`
	// Agent é o id de um agente homologado; vazio, vale o padrão.
	Agent string `json:"agent"`
	// WithBrief começa com o resumo de quem passou o trabalho.
	WithBrief bool `json:"withBrief,omitempty"`
	// WithPrompt começa com o pedido guardado ao criar a sandbox.
	WithPrompt bool `json:"withPrompt,omitempty"`
	// Prompt é a primeira mensagem, escrita ou revista pela pessoa.
	Prompt string `json:"prompt,omitempty"`
	// PlaybookID é de onde Prompt saiu, e só conta o uso.
	PlaybookID string `json:"playbookId,omitempty"`
}

type createdSession struct {
	Name string `json:"name"`
}

// handleCreateSession abre uma sessão com o agente do blueprint. O corpo só
// aceita o nome: o comando nunca vem do navegador (sem shell na sandbox).
func (s *Server) handleCreateSession(w http.ResponseWriter, r *http.Request) {
	var req newSession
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
	_, background := protocol.BackgroundID(req.Name)
	if req.WithBrief && !background { // um agente que já roda não recebe outra mensagem
		if cmd, err = s.svc.WithBrief(r.Context(), UserFrom(r), sb.ID, cmd); err != nil {
			writeDomainError(w, err)
			return
		}
	}
	giveBack := func() {}
	if !background {
		if cmd, giveBack, err = s.firstPrompt(r, sb, req, cmd); err != nil {
			writeDomainError(w, err)
			return
		}
	}
	mark := authorship.Mark{Mode: authorship.Assisted}
	if background {
		// A pessoa só abre a tela: o trabalho já corria, e quem o começou foi a
		// própria sandbox. Vale a origem dela.
		mark = s.svc.SessionMark(r.Context(), sb, "")
	}
	name, err := s.svc.OpenSession(r.Context(), s.relay, sb, cp.SessionRequest{Name: req.Name, Launch: cmd, Mark: mark})
	if err != nil {
		giveBack()
	}
	if errors.Is(err, cp.ErrSandboxOutdated) {
		writeDomainError(w, err)
		return
	}
	if err != nil {
		writeError(w, http.StatusBadGateway, "agent_error", err.Error())
		return
	}
	if !background {
		s.countPlaybook(r, req.PlaybookID)
	}
	s.svc.Audit(r.Context(), UserFrom(r), "session.create", sb.ID, name)
	writeJSON(w, http.StatusCreated, createdSession{name})
}

// firstPrompt põe na sessão o pedido da pessoa: o guardado com a sandbox ou o de agora.
// giveBack devolve o guardado, se a sessão não abrir.
func (s *Server) firstPrompt(r *http.Request, sb cp.Sandbox, req newSession, launch cp.AgentLaunch) (_ cp.AgentLaunch, giveBack func(), err error) {
	starts := 0
	for _, asked := range []bool{req.WithBrief, req.WithPrompt, req.Prompt != ""} {
		if asked {
			starts++
		}
	}
	if starts > 1 {
		return launch, nil, fmt.Errorf("%w: a sessão começa com um texto só: o resumo, o pedido guardado ou um novo", cp.ErrInvalidInput)
	}
	if _, err := s.usablePlaybook(r, req.PlaybookID, sb.TeamID); err != nil {
		return launch, nil, err
	}
	text, giveBack := req.Prompt, func() {}
	if req.WithPrompt {
		if text, giveBack, err = s.svc.TakeFirstPrompt(r.Context(), sb.ID); err != nil {
			return launch, nil, err
		}
	}
	if launch, err = s.svc.WithPrompt(UserFrom(r), launch, text); err != nil {
		giveBack()
	}
	return launch, giveBack, err
}

// handleFirstPrompt mostra o pedido que a sandbox ainda não recebeu.
func (s *Server) handleFirstPrompt(w http.ResponseWriter, r *http.Request) {
	p, err := s.svc.FirstPrompt(r.Context(), UserFrom(r), r.PathValue("id"))
	respond(w, http.StatusOK)(p, err)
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
		if login := loginFrom(r); login.ID != "" && isWebSocket(r) {
			// O terminal fica aberto por horas: ele acaba com o login.
			held, release := s.sessions.Hold(r.Context(), user.ID, login.ID)
			defer release()
			r = r.WithContext(held)
			// Só o dono chega aqui. O que ele faz com este login diz se está diante da sessão.
			defer s.sharing.OwnerScreen(sb.ID, r.PathValue("name"), login.ID)()
		}
		s.relay.ServeHTTP(w, r)
	}
}

// handleKillSession encerra a sessão e, com ela, os convites para acompanhá-la.
func (s *Server) handleKillSession(w http.ResponseWriter, r *http.Request) {
	status := &statusRecorder{ResponseWriter: w}
	s.relayed("session.kill")(status, r)
	if status.code != http.StatusNoContent {
		return
	}
	if err := s.sharing.EndSession(r.Context(), r.PathValue("id"), r.PathValue("name")); err != nil {
		s.log.WarnContext(r.Context(), "os convites da sessão encerrada não foram apagados", "sandbox", r.PathValue("id"), "erro", err)
	}
}

// statusRecorder guarda o status que o Relay respondeu.
type statusRecorder struct {
	http.ResponseWriter
	code int
}

func (r *statusRecorder) WriteHeader(code int) {
	r.code = code
	r.ResponseWriter.WriteHeader(code)
}

func (r *statusRecorder) Unwrap() http.ResponseWriter { return r.ResponseWriter }

// ErrNoRelay é devolvido quando o Relay não está configurado.
var ErrNoRelay = errors.New("relay não configurado")

package controlplane

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"remote-agents/internal/agenttoken"
	"remote-agents/internal/controlplane/provider"
	"remote-agents/internal/controlplane/scm"
	"remote-agents/internal/egress"
	"remote-agents/internal/protocol"
)

// LiveSandbox é o estado ao vivo de uma sandbox conectada ao Relay.
type LiveSandbox struct {
	ID       string                 `json:"id"`
	Version  string                 `json:"version"`
	Sessions []protocol.SessionInfo `json:"sessions"`
}

// LiveSource consulta o Relay.
type LiveSource interface {
	List(ctx context.Context) ([]LiveSandbox, error)
}

// GitCredential é o acesso de um usuário a um SCM.
type GitCredential struct {
	BaseURL string
	Token   string
}

// UserSecrets fornece o que é injetado nas sandboxes de um usuário.
type UserSecrets interface {
	// Env devolve as variáveis de ambiente definidas pelo usuário.
	Env(ctx context.Context, userID string) (map[string]string, error)
	// GitLab devolve a credencial do GitLab do usuário, se configurada.
	GitLab(ctx context.Context, userID string) (GitCredential, bool, error)
	// GitHub devolve a credencial do GitHub do usuário, se configurada.
	GitHub(ctx context.Context, userID string) (GitCredential, bool, error)
}

// Config reúne o que o orquestrador precisa para montar as sandboxes.
type Config struct {
	AgentKey       []byte
	AgentTokenTTL  time.Duration
	AgentRelayURL  string // como o agentd alcança o Relay (ex.: wss://relay:8080)
	RelayCA        string // CA do Relay em PEM, entregue às sandboxes
	RelayHost      string // host do Relay, que não passa pelo proxy
	EgressProxy    string // proxy de saída das sandboxes
	Network        string
	SandboxImage   string
	OrgContext     string        // instruções da empresa entregues a todo agente
	MaxPerUser     int           // padrão de Limits.SandboxesPerUser
	IdleTimeout    time.Duration // padrão de Limits.IdleSuspend
	WorkspaceMount string
	HomeMount      string
	LoginMount     string
	LivePoll       time.Duration // intervalo ao esperar uma sandbox se conectar
}

// Valores padrão das montagens dentro da sandbox.
const (
	DefaultWorkspaceMount = "/home/dev/workspace"
	DefaultHomeMount      = "/home/dev/.agent-home"
	DefaultLoginMount     = "/home/dev/.agent-login"
)

// SandboxView é a sandbox como a interface a vê: registro + estado ao vivo.
type SandboxView struct {
	Sandbox
	OwnerName string                 `json:"ownerName"`
	Connected bool                   `json:"connected"`
	Version   string                 `json:"version,omitempty"`
	Sessions  []protocol.SessionInfo `json:"sessions"`
}

// CreateSandboxRequest é o pedido de uma nova sandbox.
type CreateSandboxRequest struct {
	Title     string `json:"title"`
	Blueprint string `json:"blueprint"`
	RepoURL   string `json:"repoUrl"`
	Branch    string `json:"branch"`
	SaveWIP   bool   `json:"saveWip"`
	// auto marca o título que veio de uma tarefa: o agente pode melhorá-lo.
	auto bool
}

// Service orquestra o ciclo de vida das sandboxes.
type Service struct {
	cfg        Config
	store      Store
	prov       provider.Provider
	live       LiveSource
	secrets    UserSecrets
	builtin    []Blueprint
	log        *slog.Logger
	now        func() time.Time
	wg         sync.WaitGroup
	background context.Context
}

// NewService cria o orquestrador. secrets pode ser nil (nada é injetado).
func NewService(cfg Config, store Store, prov provider.Provider, live LiveSource, secrets UserSecrets, builtin []Blueprint, log *slog.Logger) *Service {
	if cfg.WorkspaceMount == "" {
		cfg.WorkspaceMount = DefaultWorkspaceMount
	}
	if cfg.HomeMount == "" {
		cfg.HomeMount = DefaultHomeMount
	}
	if cfg.LoginMount == "" {
		cfg.LoginMount = DefaultLoginMount
	}
	if cfg.AgentTokenTTL == 0 {
		cfg.AgentTokenTTL = 30 * 24 * time.Hour
	}
	if cfg.LivePoll == 0 {
		cfg.LivePoll = 2 * time.Second
	}
	if cfg.MaxPerUser == 0 {
		cfg.MaxPerUser = 5
	}
	return &Service{
		cfg: cfg, store: store, prov: prov, live: live, secrets: secrets, builtin: builtin, log: log,
		now: time.Now, background: context.Background(),
	}
}

// Wait espera as operações assíncronas em andamento (usado em testes e no desligamento).
func (s *Service) Wait() { s.wg.Wait() }

// go executa uma operação de ciclo de vida fora da requisição HTTP.
func (s *Service) async(fn func(ctx context.Context)) { s.asyncFor(10*time.Minute, fn) }

func (s *Service) asyncFor(limit time.Duration, fn func(ctx context.Context)) {
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		ctx, cancel := context.WithTimeout(s.background, limit)
		defer cancel()
		fn(ctx)
	}()
}

// Audit registra uma ação; falhas de auditoria são logadas, não interrompem a operação.
func (s *Service) Audit(ctx context.Context, actor User, action, target, detail string) {
	e := AuditEntry{ActorID: actor.ID, Actor: actor.Name, Action: action, Target: target, Detail: detail}
	if err := s.store.AppendAudit(ctx, e); err != nil {
		s.log.Error("falha ao registrar auditoria", "acao", action, "erro", err)
	}
}

// Blueprints devolve os embutidos e os salvos, com as edições em vigor.
func (s *Service) Blueprints(ctx context.Context) ([]Blueprint, error) {
	saved, err := s.store.ListBlueprints(ctx)
	if err != nil {
		return nil, err
	}
	ready, err := s.store.ReadyBlueprintVersions(ctx)
	if err != nil {
		return nil, err
	}
	edits := make(map[string]BlueprintVersion, len(ready))
	for _, v := range ready {
		edits[v.BlueprintID] = v
	}
	all := append(append([]Blueprint{}, s.builtin...), saved...)
	for i, b := range all {
		if v, ok := edits[b.ID]; ok {
			if all[i], err = applyVersion(b, v); err != nil {
				s.log.Error("versão de blueprint ilegível; valendo a original", "blueprint", b.ID, "versao", v.Version, "erro", err)
			}
		}
	}
	return all, nil
}

func (s *Service) blueprint(ctx context.Context, id string) (Blueprint, error) {
	all, err := s.Blueprints(ctx)
	if err != nil {
		return Blueprint{}, err
	}
	for _, b := range all {
		if b.ID == id {
			return b, nil
		}
	}
	return Blueprint{}, fmt.Errorf("%w: blueprint %q não existe", ErrInvalidInput, id)
}

var branchPattern = regexp.MustCompile(`^[A-Za-z0-9._/-]{1,100}$`)

func validateRepo(req CreateSandboxRequest) error {
	if req.RepoURL != "" {
		u, err := url.Parse(req.RepoURL)
		if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || strings.Count(strings.Trim(u.Path, "/"), "/") < 1 {
			return fmt.Errorf("%w: use a URL HTTPS do repositório (ex.: https://gitlab.com/grupo/projeto.git)", ErrInvalidInput)
		}
	}
	if req.Branch != "" && (!branchPattern.MatchString(req.Branch) || strings.Contains(req.Branch, "..")) {
		return fmt.Errorf("%w: nome de branch inválido", ErrInvalidInput)
	}
	return nil
}

// newSandboxID gera "sbx-" + 6 caracteres base32 minúsculos.
func newSandboxID() (string, error) {
	const alphabet = "abcdefghijklmnopqrstuvwxyz234567"
	b := make([]byte, 6)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	for i := range b {
		b[i] = alphabet[int(b[i])%len(alphabet)]
	}
	return "sbx-" + string(b), nil
}

// CreateSandbox registra a sandbox e a provisiona em segundo plano.
func (s *Service) CreateSandbox(ctx context.Context, user User, req CreateSandboxRequest) (Sandbox, error) {
	if err := validateRepo(req); err != nil {
		return Sandbox{}, err
	}
	bp, err := s.chooseBlueprint(ctx, user, req.Blueprint, req.RepoURL)
	if err != nil {
		return Sandbox{}, err
	}
	title, err := cleanTitle(req.Title)
	if err != nil {
		return Sandbox{}, err
	}
	mine, err := s.store.ListSandboxes(ctx, user.ID)
	if err != nil {
		return Sandbox{}, err
	}
	limits, err := s.Limits(ctx)
	if err != nil {
		return Sandbox{}, err
	}
	if len(mine) >= limits.SandboxesPerUser {
		return Sandbox{}, fmt.Errorf("%w: limite de %d sandboxes por usuário; remova uma antes", ErrConflict, limits.SandboxesPerUser)
	}
	id, err := newSandboxID()
	if err != nil {
		return Sandbox{}, err
	}
	sb := Sandbox{ID: id, OwnerID: user.ID, Title: title, TitleByUser: title != "" && !req.auto, Blueprint: bp.ID, RepoURL: req.RepoURL, Branch: req.Branch, SaveWIP: req.SaveWIP && req.RepoURL != "", State: StateProvisioning}
	if err := s.store.CreateSandbox(ctx, sb); err != nil {
		return Sandbox{}, err
	}
	s.Audit(ctx, user, "sandbox.create", id, "blueprint="+bp.ID)
	s.async(func(ctx context.Context) { s.provision(ctx, user, sb, bp) })
	return s.store.GetSandbox(ctx, id)
}

func (s *Service) provision(ctx context.Context, user User, sb Sandbox, bp Blueprint) {
	spec, err := s.buildSpec(ctx, user, sb, bp)
	var base RepoBase
	known, fresh := false, false
	if err == nil && s.wantsRepoBase(sb, bp) {
		if base, known = s.repoBase(ctx, sb); known {
			spec.TemplateVolume, spec.Env["AGENTD_REPO_BASE"] = base.Volume, "true"
			fresh = s.now().Sub(base.CreatedAt) < repoBaseAge
		}
	}
	var ref string
	if err == nil {
		ref, err = s.prov.Create(ctx, spec)
	}
	s.finish(ctx, sb.ID, StateProvisioning, ref, err)
	switch {
	case err != nil && known:
		// Na dúvida, a próxima tentativa clona de novo.
		if dropErr := s.store.DeleteRepoBase(ctx, base.Volume); dropErr == nil {
			s.dropTemplate(ctx, base.Volume)
		}
	case err == nil && !fresh && s.wantsRepoBase(sb, bp):
		s.saveRepoBase(ctx, sb)
	}
}

// finish aplica o resultado de uma operação assíncrona na máquina de estados.
func (s *Service) finish(ctx context.Context, id string, from SandboxState, ref string, opErr error) {
	ev, msg := EventSucceeded, ""
	if opErr != nil {
		ev, msg = EventFailed, opErr.Error()
		s.log.Error("operação de sandbox falhou", "sandbox", id, "estado", from, "erro", opErr)
	}
	next, err := Transition(from, ev)
	if err != nil {
		s.log.Error("transição inesperada", "sandbox", id, "erro", err)
		return
	}
	if err := s.store.UpdateSandbox(ctx, id, next, ref, msg); err != nil {
		s.log.Error("falha ao atualizar sandbox", "sandbox", id, "erro", err)
	}
}

var envNamePattern = regexp.MustCompile(`^[A-Z_][A-Z0-9_]{0,63}$`)

// reservedEnv são variáveis que o usuário não pode sobrescrever.
func reservedEnv(name string) bool {
	switch {
	case strings.HasPrefix(name, "AGENTD_"), strings.HasPrefix(name, "CLAUDE_CONFIG"),
		strings.Contains(name, "PROXY"), name == "GITLAB_TOKEN", name == "GITLAB_HOST", name == "PATH", name == "HOME":
		return true
	}
	return false
}

// ValidEnvName informa se o nome é aceito como variável de ambiente do usuário.
func ValidEnvName(name string) bool {
	return envNamePattern.MatchString(name) && !reservedEnv(name)
}

func (s *Service) buildSpec(ctx context.Context, user User, sb Sandbox, bp Blueprint) (provider.Spec, error) {
	token, err := agenttoken.Issue(s.cfg.AgentKey, sb.ID, s.cfg.AgentTokenTTL, s.now())
	if err != nil {
		return provider.Spec{}, err
	}
	env := map[string]string{}
	if s.secrets != nil {
		userEnv, err := s.secrets.Env(ctx, user.ID)
		if err != nil {
			return provider.Spec{}, fmt.Errorf("lendo os secrets do usuário: %w", err)
		}
		for k, v := range userEnv {
			if ValidEnvName(k) {
				env[k] = v
			}
		}
		// Só o endereço: o token fica no control plane, que o usa pela sandbox.
		cred, _, ok, err := s.gitCredential(ctx, user.ID, sb.RepoURL)
		if err != nil {
			return provider.Spec{}, err
		}
		if u, err := url.Parse(cred.BaseURL); ok && err == nil {
			env["AGENTD_GIT_HOST"] = u.Host
		}
	}
	proxyHost, goProxy := s.proxyAddresses()
	direct := []string{s.cfg.RelayHost, "localhost", "127.0.0.1"}
	if proxyHost != "" {
		direct = append(direct, proxyHost)
	}
	noProxy := strings.Join(direct, ",")
	docker := ""
	if bp.Docker {
		docker = dockerContext
	}
	saveWIP := ""
	if sb.SaveWIP {
		saveWIP = "true"
	}
	for k, v := range map[string]string{
		"AGENTD_SAVE_WIP":     saveWIP,
		"AGENTD_RELAY_URL":    s.cfg.AgentRelayURL,
		"AGENTD_RELAY_CA":     s.cfg.RelayCA,
		"AGENTD_TOKEN":        token,
		"AGENTD_SANDBOX_ID":   sb.ID,
		"AGENTD_WORKDIR":      s.cfg.WorkspaceMount,
		"AGENTD_SESSION_INIT": bp.SessionInit,
		"AGENTD_CONTEXT":      joinContext(s.cfg.OrgContext, bp.Context, docker),
		"AGENTD_SETUP":        bp.Setup,
		"AGENTD_REPO_URL":     sb.RepoURL,
		"AGENTD_REPO_BRANCH":  sb.Branch,
		"AGENTD_GIT_NAME":     user.Name,
		"AGENTD_GIT_EMAIL":    user.Email,
		"CLAUDE_CONFIG_DIR":   s.cfg.HomeMount + "/claude",
		// Só o login é compartilhado. A variável não é documentada: se deixar de
		// valer, o login passa a ser por sandbox, sem abrir o resto da pasta.
		"CLAUDE_SECURESTORAGE_CONFIG_DIR": s.cfg.LoginMount + "/claude",
		"HTTPS_PROXY":                     s.cfg.EgressProxy,
		"HTTP_PROXY":                      s.cfg.EgressProxy,
		"https_proxy":                     s.cfg.EgressProxy,
		"http_proxy":                      s.cfg.EgressProxy,
		"GOPROXY":                         goProxy,
		"NO_PROXY":                        noProxy,
		"no_proxy":                        noProxy,
	} {
		if v != "" {
			env[k] = v
		}
	}
	// Com Docker, agente e serviços dividem os recursos: o padrão é o dobro.
	mem, cpus := 2048, 2
	if bp.Docker {
		mem, cpus = 2*mem, 2*cpus
	}
	if bp.MemoryMB > 0 {
		mem = bp.MemoryMB
	}
	if bp.CPUs > 0 {
		cpus = bp.CPUs
	}
	image := bp.Image
	if image == "" {
		image = s.cfg.SandboxImage
	}
	return provider.Spec{
		SandboxID: sb.ID, OwnerID: user.ID, Image: image, HelperImage: s.cfg.SandboxImage, Env: env, MemoryMB: mem, CPUs: cpus, DiskGB: bp.DiskGB, Docker: bp.Docker, Network: s.cfg.Network,
		WorkspaceVolume: WorkspaceVolume(sb.ID), WorkspaceMount: s.cfg.WorkspaceMount,
		HomeVolume: HomeVolume(sb.ID), HomeMount: s.cfg.HomeMount,
		LoginVolume: LoginVolume(user.ID), LoginMount: s.cfg.LoginMount,
		TemplateVolume: bp.TemplateVolume,
	}, nil
}

// GitAccess é a credencial que o control plane usa no git de uma sandbox.
type GitAccess struct {
	SandboxID string
	Owner     User
	RepoURL   string
	BaseURL   string // servidor da conta conectada
	Username  string
	Token     string
}

// AgentGit acha a credencial do repositório da sandbox. Ela fica no control
// plane. Vale também antes de a sandbox rodar, por causa do primeiro clone.
func (s *Service) AgentGit(ctx context.Context, sandboxID string) (GitAccess, error) {
	sb, err := s.store.GetSandbox(ctx, sandboxID)
	if err != nil {
		return GitAccess{}, err
	}
	if sb.State == StateSuspended {
		return GitAccess{}, fmt.Errorf("%w: a sandbox está suspensa", ErrConflict)
	}
	owner, err := s.store.GetUser(ctx, sb.OwnerID)
	if err != nil {
		return GitAccess{}, err
	}
	cred, username, ok, err := s.gitCredential(ctx, owner.ID, sb.RepoURL)
	if err != nil {
		return GitAccess{}, err
	}
	if !ok {
		return GitAccess{}, fmt.Errorf("%w: nenhuma conta conectada é do servidor deste repositório", ErrNotFound)
	}
	return GitAccess{SandboxID: sb.ID, Owner: owner, RepoURL: sb.RepoURL, BaseURL: cred.BaseURL, Username: username, Token: cred.Token}, nil
}

// gitCredential devolve a conta que fica no mesmo host do repositório e o
// usuário que o servidor espera junto do token.
func (s *Service) gitCredential(ctx context.Context, userID, repoURL string) (GitCredential, string, bool, error) {
	if s.secrets == nil || repoURL == "" {
		return GitCredential{}, "", false, nil
	}
	cred, ok, err := s.secrets.GitLab(ctx, userID)
	if err != nil {
		return GitCredential{}, "", false, fmt.Errorf("lendo a credencial do GitLab: %w", err)
	}
	if ok && scm.SameHost(repoURL, cred.BaseURL) {
		return cred, "oauth2", true, nil
	}
	cred, ok, err = s.secrets.GitHub(ctx, userID)
	if err != nil {
		return GitCredential{}, "", false, fmt.Errorf("lendo a credencial do GitHub: %w", err)
	}
	if ok && scm.SameHost(repoURL, cred.BaseURL) {
		return cred, "x-access-token", true, nil
	}
	return GitCredential{}, "", false, nil
}

// proxyAddresses devolve o nome do proxy de saída, que a sandbox alcança direto,
// e o espelho de módulos Go que fica nele.
func (s *Service) proxyAddresses() (host, goProxy string) {
	u, err := url.Parse(s.cfg.EgressProxy)
	if err != nil || u.Host == "" {
		return "", ""
	}
	return u.Hostname(), strings.TrimSuffix(u.JoinPath(egress.GoPrefix).String(), "/")
}

// dockerContext conta ao agente o que ele tem e o que não adianta tentar.
const dockerContext = `## Docker

Esta sandbox tem um Docker só dela: use docker, docker compose e docker buildx normalmente para subir a stack e rodar testes de ponta a ponta. As imagens e os volumes sobrevivem à suspensão e são apagados com a sandbox.
A saída para a internet passa pelo proxy da empresa, já configurado para builds e containers; só os domínios liberados respondem. Em Dockerfile que baixa módulos Go, declare ARG GOPROXY e construa com --build-arg GOPROXY. Se um serviço chamar outro por HTTP e a resposta vier do proxy, inclua o nome do serviço em NO_PROXY e no_proxy no compose.`

func joinContext(parts ...string) string {
	var out []string
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return strings.Join(out, "\n\n")
}

// WorkspaceVolume é o nome do volume de código da sandbox.
func WorkspaceVolume(sandboxID string) string { return "ra-ws-" + sandboxID }

// HomeVolume é o nome do volume com a configuração e o histórico do client.
func HomeVolume(sandboxID string) string { return "ra-cfg-" + sandboxID }

// LoginVolume é o nome do volume com o login do client do usuário. O prefixo
// vem de quando a home inteira era compartilhada: quem já entrou continua.
func LoginVolume(userID string) string { return "ra-home-" + strings.ReplaceAll(userID, "-", "") }

// Get devolve a sandbox se o usuário puder acessá-la (dono ou admin).
func (s *Service) Get(ctx context.Context, user User, id string) (Sandbox, error) {
	sb, err := s.store.GetSandbox(ctx, id)
	if err != nil {
		return Sandbox{}, err
	}
	if sb.OwnerID != user.ID && !user.IsAdmin() {
		// Não revela a existência de sandboxes de outros usuários.
		return Sandbox{}, ErrNotFound
	}
	return sb, nil
}

// List devolve as sandboxes visíveis ao usuário, com o estado ao vivo do Relay.
func (s *Service) List(ctx context.Context, user User) ([]SandboxView, error) {
	owner := user.ID
	if user.IsAdmin() {
		owner = ""
	}
	sbs, err := s.store.ListSandboxes(ctx, owner)
	if err != nil {
		return nil, err
	}
	return s.views(ctx, sbs), nil
}

// View devolve uma sandbox com o estado ao vivo do Relay.
func (s *Service) View(ctx context.Context, user User, id string) (SandboxView, error) {
	sb, err := s.Get(ctx, user, id)
	if err != nil {
		return SandboxView{}, err
	}
	return s.views(ctx, []Sandbox{sb})[0], nil
}

func (s *Service) views(ctx context.Context, sbs []Sandbox) []SandboxView {
	live := map[string]LiveSandbox{}
	if s.live != nil {
		list, err := s.live.List(ctx)
		if err != nil {
			s.log.Warn("Relay indisponível ao listar sandboxes", "erro", err)
		}
		for _, l := range list {
			live[l.ID] = l
		}
	}
	names := map[string]string{}
	out := make([]SandboxView, 0, len(sbs))
	for _, sb := range sbs {
		if _, ok := names[sb.OwnerID]; !ok {
			if u, err := s.store.GetUser(ctx, sb.OwnerID); err == nil {
				names[sb.OwnerID] = u.Name
			}
		}
		v := SandboxView{Sandbox: sb, OwnerName: names[sb.OwnerID], Sessions: []protocol.SessionInfo{}}
		if l, ok := live[sb.ID]; ok {
			v.Connected, v.Version = true, l.Version
			if l.Sessions != nil {
				v.Sessions = l.Sessions
			}
		}
		out = append(out, v)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// AgentCommand devolve o agente que as sessões da sandbox executam. Sessões
// sempre rodam um agente: blueprints sem agente não abrem sessões.
func (s *Service) AgentCommand(ctx context.Context, sb Sandbox) (string, error) {
	bp, err := s.blueprint(ctx, sb.Blueprint)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(bp.SessionInit) == "" {
		return "", fmt.Errorf("%w: o blueprint %q não define um agente", ErrConflict, bp.ID)
	}
	return bp.SessionInit, nil
}

// SessionCommand devolve o comando de uma sessão nova. O nome de um agente em
// segundo plano ("bg-<id>") abre esse agente em vez de começar outro.
func (s *Service) SessionCommand(ctx context.Context, sb Sandbox, name string) (string, error) {
	cmd, err := s.AgentCommand(ctx, sb)
	if err != nil {
		return "", err
	}
	if id, ok := protocol.BackgroundID(name); ok && strings.Fields(cmd)[0] == "claude" {
		return "claude attach " + id, nil
	}
	return cmd, nil
}

// Limites das sessões abertas pelo próprio agente.
const (
	maxAgentSessions = 10
	maxAgentPrompt   = 8000
)

// AgentSessionCommand monta o comando de uma sessão pedida pelo agente da
// sandbox e devolve o dono dela, em nome de quem a ação é auditada.
func (s *Service) AgentSessionCommand(ctx context.Context, sandboxID, prompt string) (string, User, error) {
	sb, owner, err := s.AgentSandbox(ctx, sandboxID)
	if err != nil {
		return "", User{}, err
	}
	prompt = strings.TrimSpace(prompt)
	// Um "-" no começo viraria uma opção do agente, como pular permissões.
	if strings.HasPrefix(prompt, "-") || strings.ContainsRune(prompt, 0) || utf8.RuneCountInString(prompt) > maxAgentPrompt {
		return "", User{}, fmt.Errorf("%w: a instrução não pode começar com \"-\" nem passar de %d caracteres", ErrInvalidInput, maxAgentPrompt)
	}
	if s.live != nil {
		list, err := s.live.List(ctx)
		if err != nil {
			return "", User{}, err
		}
		for _, l := range list {
			if l.ID == sandboxID && len(l.Sessions) >= maxAgentSessions {
				return "", User{}, fmt.Errorf("%w: a sandbox já tem %d sessões; encerre uma antes", ErrConflict, len(l.Sessions))
			}
		}
	}
	cmd, err := s.AgentCommand(ctx, sb)
	if err == nil && prompt != "" {
		cmd += " " + AnsiCQuote(prompt)
	}
	return cmd, owner, err
}

// connected informa se o agentd da sandbox está conectado ao Relay.
func (s *Service) connected(ctx context.Context, sandboxID string) bool {
	if s.live == nil {
		return false
	}
	list, err := s.live.List(ctx)
	if err != nil {
		return false
	}
	for _, l := range list {
		if l.ID == sandboxID {
			return true
		}
	}
	return false
}

// changeState aplica o evento e roda a operação do provider em segundo plano.
func (s *Service) changeState(ctx context.Context, user User, id string, ev Event, action string, op func(ctx context.Context, sb Sandbox) error) (Sandbox, error) {
	sb, err := s.Get(ctx, user, id)
	if err != nil {
		return Sandbox{}, err
	}
	next, err := Transition(sb.State, ev)
	if err != nil {
		return Sandbox{}, err
	}
	if err := s.store.UpdateSandbox(ctx, id, next, "", ""); err != nil {
		return Sandbox{}, err
	}
	s.Audit(ctx, user, action, id, "")
	current := sb // cópia: a goroutine não compartilha a variável devolvida
	s.async(func(ctx context.Context) { s.finish(ctx, id, next, "", op(ctx, current)) })
	sb.State = next
	return sb, nil
}

// Suspend para a sandbox, mantendo os volumes. O agentd salva o WIP ao receber o sinal, se a
// sandbox foi criada com SaveWIP.
func (s *Service) Suspend(ctx context.Context, user User, id string) (Sandbox, error) {
	return s.suspend(ctx, user, id, "sandbox.suspend")
}

func (s *Service) suspend(ctx context.Context, user User, id, action string) (Sandbox, error) {
	return s.changeState(ctx, user, id, EventSuspend, action, func(ctx context.Context, sb Sandbox) error {
		return s.prov.Stop(ctx, sb.ProviderRef)
	})
}

// Resume religa a sandbox suspensa (ou tenta de novo uma que falhou).
func (s *Service) Resume(ctx context.Context, user User, id string) (Sandbox, error) {
	return s.changeState(ctx, user, id, EventResume, "sandbox.resume", func(ctx context.Context, sb Sandbox) error {
		if sb.ProviderRef == "" {
			// Falhou antes de existir: provisiona do zero.
			owner, err := s.store.GetUser(ctx, sb.OwnerID)
			if err != nil {
				return err
			}
			bp, err := s.blueprint(ctx, sb.Blueprint)
			if err != nil {
				return err
			}
			spec, err := s.buildSpec(ctx, owner, sb, bp)
			if err != nil {
				return err
			}
			ref, err := s.prov.Create(ctx, spec)
			if err == nil {
				return s.store.UpdateSandbox(ctx, sb.ID, StateResuming, ref, "")
			}
			return err
		}
		return s.prov.Start(ctx, sb.ProviderRef)
	})
}

// Delete remove container e workspace da sandbox. A home do usuário fica.
func (s *Service) Delete(ctx context.Context, user User, id string) error {
	sb, err := s.Get(ctx, user, id)
	if err != nil {
		return err
	}
	if _, err := Transition(sb.State, EventDelete); err != nil {
		return err
	}
	if err := s.store.UpdateSandbox(ctx, id, StateDeleting, "", ""); err != nil {
		return err
	}
	s.Audit(ctx, user, "sandbox.delete", id, "")
	s.async(func(ctx context.Context) {
		if err := s.destroy(ctx, sb); err != nil {
			s.finish(ctx, id, StateDeleting, "", err)
			return
		}
		if err := s.store.DeleteSandbox(ctx, id); err != nil {
			s.log.Error("falha ao apagar registro da sandbox", "sandbox", id, "erro", err)
		}
	})
	return nil
}

func (s *Service) destroy(ctx context.Context, sb Sandbox) error {
	if sb.ProviderRef != "" {
		// Parada ordenada primeiro: o agentd usa o SIGTERM para salvar o WIP.
		if err := s.prov.Stop(ctx, sb.ProviderRef); err != nil && !errors.Is(err, provider.ErrNotFound) {
			s.log.Warn("parada ordenada falhou; removendo mesmo assim", "sandbox", sb.ID, "erro", err)
		}
		if err := s.prov.Delete(ctx, sb.ProviderRef); err != nil && !errors.Is(err, provider.ErrNotFound) {
			return err
		}
	}
	for _, volume := range []string{WorkspaceVolume(sb.ID), HomeVolume(sb.ID)} {
		if err := s.prov.DeleteVolume(ctx, volume); err != nil && !errors.Is(err, provider.ErrNotFound) {
			return err
		}
	}
	return nil
}

// Reconcile corrige sandboxes que ficaram em estado intermediário (ex.: o
// control plane reiniciou no meio de uma operação).
func (s *Service) Reconcile(ctx context.Context) error {
	if err := s.store.FailBuildingVersions(ctx, "\nErro: a construção foi interrompida; salve de novo.\n"); err != nil {
		return err
	}
	sbs, err := s.store.ListSandboxes(ctx, "")
	if err != nil {
		return err
	}
	for _, sb := range sbs {
		if !sb.State.Busy() {
			continue
		}
		if sb.State == StateDeleting {
			if err := s.destroy(ctx, sb); err == nil {
				_ = s.store.DeleteSandbox(ctx, sb.ID)
				continue
			}
		}
		running := false
		if sb.ProviderRef != "" {
			running, _ = s.prov.Running(ctx, sb.ProviderRef)
		}
		state, msg := StateFailed, "operação interrompida; tente retomar"
		switch {
		case running:
			state, msg = StateRunning, ""
		case sb.State == StateSuspending && sb.ProviderRef != "":
			state, msg = StateSuspended, ""
		}
		if err := s.store.UpdateSandbox(ctx, sb.ID, state, "", msg); err != nil {
			return err
		}
		s.log.Info("sandbox reconciliada", "sandbox", sb.ID, "de", sb.State, "para", state)
	}
	return nil
}

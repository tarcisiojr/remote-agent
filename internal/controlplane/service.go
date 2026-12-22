package controlplane

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"remote-agents/internal/adapter"
	"remote-agents/internal/controlplane/provider"
	"remote-agents/internal/controlplane/scm"
	"remote-agents/internal/ids"
	"remote-agents/internal/protocol"
)

// LiveSandbox é o estado ao vivo de uma sandbox conectada ao Relay.
type LiveSandbox struct {
	ID       string                 `json:"id"`
	Version  string                 `json:"version"`
	Sessions []protocol.SessionInfo `json:"sessions"`
	// Ports são as portas abertas na sandbox, que a pessoa pode abrir no preview.
	Ports []int `json:"ports,omitempty"`
}

// LiveSource consulta o Relay.
type LiveSource interface {
	List(ctx context.Context) ([]LiveSandbox, error)
}

// SessionCommands cria sessões e digita nelas (implementado pelo cliente do Relay).
type SessionCommands interface {
	CreateSession(ctx context.Context, sandboxID, name, command string) (string, error)
	SendInput(ctx context.Context, sandboxID, session, text string) error
}

// UserSecrets fornece o que é injetado nas sandboxes de um usuário.
type UserSecrets interface {
	// Env devolve as variáveis de ambiente definidas pelo usuário.
	Env(ctx context.Context, userID string) (map[string]string, error)
	ConnectionTokens
}

// Config reúne o que o orquestrador precisa para montar as sandboxes.
type Config struct {
	SCM           scm.Registry // servidores de código em que as pessoas conectam contas
	AgentKey      []byte
	AgentTokenTTL time.Duration
	AgentRelayURL string // como o agentd alcança o Relay (ex.: wss://relay:8080)
	RelayCA       string // CA do Relay em PEM, entregue às sandboxes
	RelayHost     string // host do Relay, que não passa pelo proxy
	// Preview diz que a pessoa abre no navegador as portas da sandbox (ADR 0010).
	Preview      bool
	EgressProxy  string // proxy de saída das sandboxes
	Network      string
	SandboxImage string
	// AgentImages é a imagem de cada agente que vem com a plataforma (id →
	// imagem), montada como a dos cadastrados. Sem ela, o agente precisa
	// estar na imagem do blueprint.
	AgentImages    map[string]string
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
	OwnerName string `json:"ownerName"`
	// Can são as ações que quem pediu pode fazer nela.
	Can       []Action               `json:"can"`
	Connected bool                   `json:"connected"`
	Version   string                 `json:"version,omitempty"`
	Sessions  []protocol.SessionInfo `json:"sessions"`
	// Ports são as portas abertas, que o dono pode abrir no preview.
	Ports []int `json:"ports"`
	// ConnectionID é a conta de código da sandbox, só para quem pode trocá-la.
	ConnectionID string `json:"connectionId,omitempty"`
}

// CreateSandboxRequest é o pedido de uma nova sandbox.
type CreateSandboxRequest struct {
	Title     string `json:"title"`
	Blueprint string `json:"blueprint"`
	RepoURL   string `json:"repoUrl"`
	Branch    string `json:"branch"`
	SaveWIP   bool   `json:"saveWip"`
	// ConnectionID é a conta de código da pessoa que a sandbox usa sempre;
	// vazio, a plataforma escolhe pelo endereço do repositório.
	ConnectionID string `json:"connectionId"`
	// TeamID é o time que vê a sandbox; vazio, ela é pessoal.
	TeamID string `json:"teamId"`
	// Auto marca o título que veio de uma tarefa: o agente pode melhorá-lo.
	Auto bool `json:"-"`
	// Pool cria a sandbox como reserva do gatilho (só a automação).
	Pool string `json:"-"`
}

// ServiceStore é o que o ciclo de vida das sandboxes guarda e consulta.
type ServiceStore interface {
	SandboxStore
	RepoBaseStore
	LinkStore
	LimitStore
	AgentStore
	AuditStore
	AccountStore
	GetUser(ctx context.Context, id string) (User, error)
	ListTasks(ctx context.Context, ownerID string) ([]Task, error)
	RepoBlueprint(ctx context.Context, ownerID, repo string) (string, error)
	SetRepoBlueprint(ctx context.Context, ownerID, repo, blueprintID string) error
	EmitEvents(ctx context.Context, facts ...Fact) error
}

// BlueprintSource diz como nasce uma sandbox.
type BlueprintSource interface {
	ByID(ctx context.Context, id string) (Blueprint, error)
	// Choose confere se a pessoa pode usar o blueprint e resolve AutoBlueprint.
	Choose(ctx context.Context, user User, id, repoURL string) (Blueprint, error)
}

// Service orquestra o ciclo de vida das sandboxes.
type Service struct {
	Background
	cfg        Config
	store      ServiceStore
	prov       provider.Provider
	live       LiveSource
	secrets    UserSecrets
	accounts   *Accounts
	blueprints BlueprintSource
	env        EnvCommands
	workspace  WorkspaceReader
	egressSync func(ctx context.Context) error
	notices    notices
	meter      Meter
	log        *slog.Logger
	now        func() time.Time
}

// NewService cria o orquestrador. secrets pode ser nil (nada é injetado).
func NewService(cfg Config, store ServiceStore, prov provider.Provider, live LiveSource, secrets UserSecrets, blueprints BlueprintSource, log *slog.Logger) *Service {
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
		cfg: cfg, store: store, prov: prov, live: live, secrets: secrets, accounts: NewAccounts(store, secrets, cfg.SCM), blueprints: blueprints, log: log,
		now: time.Now, meter: noMeter{},
	}
}

// async executa uma operação de ciclo de vida fora da requisição HTTP.
func (s *Service) async(from context.Context, fn func(ctx context.Context)) {
	s.GoFrom(from, 10*time.Minute, fn)
}

// Audit registra uma ação; falhas de auditoria são logadas, não interrompem a operação.
func (s *Service) Audit(ctx context.Context, actor User, action, target, detail string) {
	e := AuditEntry{ActorID: actor.ID, Actor: actor.Name, Action: action, Target: target, Detail: detail}
	if actor.Token != nil {
		e.TokenID, e.TokenName = actor.Token.ID, actor.Token.Name
	}
	if err := s.store.AppendAudit(ctx, e); err != nil {
		s.log.ErrorContext(ctx, "falha ao registrar auditoria", "acao", action, "erro", err)
	}
}

// CreateSandbox registra a sandbox e a provisiona em segundo plano.
func (s *Service) CreateSandbox(ctx context.Context, user User, req CreateSandboxRequest) (Sandbox, error) {
	if err := CheckUse(user, req.TeamID); err != nil {
		return Sandbox{}, err
	}
	if err := ValidateRepoURL(req.RepoURL); err != nil {
		return Sandbox{}, err
	}
	if err := validateBranch(req.Branch); err != nil {
		return Sandbox{}, err
	}
	bp, err := s.blueprints.Choose(ctx, user, req.Blueprint, req.RepoURL)
	if err != nil {
		return Sandbox{}, err
	}
	title, err := cleanTitle(req.Title)
	if err != nil {
		return Sandbox{}, err
	}
	limits, err := s.Limits(ctx)
	if err != nil {
		return Sandbox{}, err
	}
	conn, err := BindConnection(ctx, s.accounts, user.ID, req.ConnectionID, req.RepoURL)
	if err != nil {
		return Sandbox{}, err
	}
	id := ids.New("sbx-")
	sb := Sandbox{ID: id, OwnerID: user.ID, TeamID: req.TeamID, ConnectionID: conn.ID, OriginTeam: bp.Origin(), Title: title, TitleByUser: title != "" && !req.Auto, Blueprint: bp.ID, RepoURL: req.RepoURL, Branch: req.Branch, SaveWIP: req.SaveWIP && req.RepoURL != "", Pool: req.Pool, State: StateProvisioning}
	if err := s.store.CreateSandbox(ctx, sb, limits.SandboxesPerUser); err != nil {
		return Sandbox{}, err
	}
	s.Audit(ctx, user, "sandbox.create", id, "blueprint="+bp.ID)
	// Lida antes de começar: a resposta é sempre a sandbox sendo criada.
	created, err := s.store.GetSandbox(ctx, id)
	s.async(ctx, func(ctx context.Context) { s.provision(ctx, user, sb, bp) })
	return created, err
}

func (s *Service) provision(ctx context.Context, user User, sb Sandbox, bp Blueprint) {
	start := time.Now()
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
	s.measure(StateProvisioning, start, err)
	s.finish(ctx, sb.ID, StateProvisioning, ref, err)
	switch {
	case err != nil && known:
		// Na dúvida, a próxima tentativa clona de novo.
		if dropErr := s.store.DeleteRepoBase(ctx, base.Volume); dropErr == nil {
			DropVolume(ctx, s.prov, s.log, base.Volume)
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
		s.log.ErrorContext(ctx, "operação de sandbox falhou", "sandbox", id, "estado", from, "erro", opErr)
	}
	next, err := Transition(from, ev)
	if err != nil {
		s.log.ErrorContext(ctx, "transição inesperada", "sandbox", id, "erro", err)
		return
	}
	if err := s.store.UpdateSandbox(ctx, id, from, next, ref, msg); err != nil {
		s.log.ErrorContext(ctx, "falha ao atualizar sandbox", "sandbox", id, "erro", err)
	}
}

// Get devolve a sandbox se a pessoa puder fazer a ação nela.
func (s *Service) Get(ctx context.Context, user User, action Action, id string) (Sandbox, error) {
	sb, err := s.store.GetSandbox(ctx, id)
	if err != nil {
		return Sandbox{}, err
	}
	if err := Authorize(user, action, sb.Resource()); err != nil {
		return Sandbox{}, err
	}
	return sb, nil
}

// GetAs é Get para quem só tem o id da pessoa, como o cookie do preview: o papel
// e o bloqueio valem os de agora.
func (s *Service) GetAs(ctx context.Context, userID string, action Action, id string) (Sandbox, error) {
	user, err := s.store.GetUser(ctx, userID)
	if err != nil {
		return Sandbox{}, err
	}
	if user.Disabled {
		return Sandbox{}, ErrNotFound
	}
	return s.Get(ctx, user, action, id)
}

// List devolve as sandboxes visíveis ao usuário, com o estado ao vivo do Relay.
func (s *Service) List(ctx context.Context, user User) ([]SandboxView, error) {
	sbs, err := s.store.ListSandboxes(ctx, ReachOf(user, ViewSandbox))
	if err != nil {
		return nil, err
	}
	// As reservas dos gatilhos aparecem quando uma tarefa as pega.
	sbs = slices.DeleteFunc(sbs, func(sb Sandbox) bool { return sb.Pool != "" })
	return s.views(ctx, user, sbs), nil
}

// View devolve uma sandbox com o estado ao vivo do Relay.
func (s *Service) View(ctx context.Context, user User, id string) (SandboxView, error) {
	sb, err := s.Get(ctx, user, ViewSandbox, id)
	if err != nil {
		return SandboxView{}, err
	}
	return s.views(ctx, user, []Sandbox{sb})[0], nil
}

func (s *Service) views(ctx context.Context, user User, sbs []Sandbox) []SandboxView {
	live := map[string]LiveSandbox{}
	if s.live != nil {
		list, err := s.live.List(ctx)
		if err != nil {
			s.log.WarnContext(ctx, "Relay indisponível ao listar sandboxes", "erro", err)
		}
		for _, l := range list {
			live[l.ID] = l
		}
	}
	names := s.OwnerNames(ctx)
	out := make([]SandboxView, 0, len(sbs))
	for _, sb := range sbs {
		v := SandboxView{Sandbox: sb, OwnerName: names(sb.OwnerID), Can: Allowed(user, "sandbox:", sb.Resource()), Sessions: []protocol.SessionInfo{}, Ports: []int{}}
		if Can(user, ChooseSandboxAccount, sb.Resource()) {
			v.ConnectionID = sb.ConnectionID
		}
		if l, ok := live[sb.ID]; ok {
			v.Connected, v.Version = true, l.Version
			if l.Ports != nil {
				v.Ports = l.Ports
			}
			if l.Sessions != nil {
				v.Sessions = l.Sessions
			}
			switch {
			case !Can(user, ReadWorkspace, sb.Resource()):
				v.Ports, v.Sessions = []int{}, outsideSessions(v.Sessions)
			case !Can(user, OpenSandbox, sb.Resource()):
				v.Sessions = withoutScreen(v.Sessions)
			}
		}
		out = append(out, v)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// outsideSessions é o que quem não abre o terminal vê das sessões: que existem
// e quando mexeram. O assunto, o aviso e as últimas linhas da tela são conteúdo.
func outsideSessions(sessions []protocol.SessionInfo) []protocol.SessionInfo {
	out := make([]protocol.SessionInfo, 0, len(sessions))
	for _, s := range sessions {
		out = append(out, protocol.SessionInfo{
			Name: s.Name, Background: s.Background, CreatedAt: s.CreatedAt, LastActivity: s.LastActivity, Attached: s.Attached, Preview: []string{},
		})
	}
	return out
}

// withoutScreen tira das sessões o que o terminal mostrou. Quem só lê, com um
// token de API, não recebe o fim da tela: pode haver um segredo impresso nela.
func withoutScreen(sessions []protocol.SessionInfo) []protocol.SessionInfo {
	out := slices.Clone(sessions)
	for i := range out {
		out[i].Preview, out[i].Alert = []string{}, nil
	}
	return out
}

// OwnerNames devolve uma função que diz o nome de uma pessoa, lembrando os que
// já leu. Quem não existe mais fica sem nome.
func (s *Service) OwnerNames(ctx context.Context) func(id string) string {
	names := map[string]string{}
	return func(id string) string {
		if _, ok := names[id]; !ok {
			u, err := s.store.GetUser(ctx, id)
			if err != nil {
				return ""
			}
			names[id] = u.Name
		}
		return names[id]
	}
}

// AgentCommand devolve o agente que as sessões da sandbox executam. Sessões
// sempre rodam um agente: blueprints sem agente não abrem sessões.
func (s *Service) AgentCommand(ctx context.Context, sb Sandbox) (string, error) {
	return s.agentCommand(ctx, sb, "")
}

// agentCommand é o comando do agente escolhido (vazio: o padrão da sandbox).
func (s *Service) agentCommand(ctx context.Context, sb Sandbox, agent string) (string, error) {
	bp, err := s.blueprints.ByID(ctx, sb.Blueprint)
	if err != nil {
		return "", err
	}
	return s.sessionAgentCommand(ctx, bp, agent)
}

// SessionCommand devolve o comando de uma sessão nova, com o agente escolhido
// (vazio: o padrão). O nome de um agente em segundo plano ("bg-<id>") abre
// esse agente em vez de começar outro.
func (s *Service) SessionCommand(ctx context.Context, sb Sandbox, name, agent string) (string, error) {
	cmd, err := s.agentCommand(ctx, sb, agent)
	if err != nil {
		return "", err
	}
	if id, ok := protocol.BackgroundID(name); ok {
		if attach := adapter.Of(cmd).Attach(id); attach != "" {
			return attach, nil
		}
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
func (s *Service) AgentSessionCommand(ctx context.Context, sandboxID, agent, prompt string) (string, User, error) {
	sb, owner, err := s.AgentSandbox(ctx, sandboxID)
	if err != nil {
		return "", User{}, err
	}
	prompt = strings.TrimSpace(prompt)
	// Um "-" no começo viraria uma opção do agente, como pular permissões.
	if strings.HasPrefix(prompt, "-") || strings.ContainsRune(prompt, 0) || utf8.RuneCountInString(prompt) > maxAgentPrompt {
		return "", User{}, fmt.Errorf("%w: a instrução não pode começar com \"-\" nem passar de %d caracteres", ErrInvalidInput, maxAgentPrompt)
	}
	live, _, err := s.Live(ctx, sandboxID)
	if err != nil {
		return "", User{}, err
	}
	if n := len(live.Sessions); n >= maxAgentSessions {
		return "", User{}, fmt.Errorf("%w: a sandbox já tem %d sessões; encerre uma antes", ErrConflict, n)
	}
	if err := s.checkSessionAgent(ctx, agent); err != nil {
		return "", User{}, err
	}
	cmd, err := s.agentCommand(ctx, sb, agent)
	if err == nil && prompt != "" {
		cmd, err = s.AgentWithPrompt(ctx, cmd, prompt)
	}
	return cmd, owner, err
}

// Live devolve o estado ao vivo da sandbox; false se o agentd dela não está
// conectado ao Relay.
func (s *Service) Live(ctx context.Context, sandboxID string) (LiveSandbox, bool, error) {
	if s.live == nil {
		return LiveSandbox{}, false, nil
	}
	list, err := s.live.List(ctx)
	if err != nil {
		return LiveSandbox{}, false, err
	}
	for _, l := range list {
		if l.ID == sandboxID {
			return l, true, nil
		}
	}
	return LiveSandbox{}, false, nil
}

// AgentSandbox devolve a sandbox de um agente e o dono dela. O id vem do token
// conferido pelo Relay, nunca de um argumento do agente.
func (s *Service) AgentSandbox(ctx context.Context, sandboxID string) (Sandbox, User, error) {
	sb, err := s.store.GetSandbox(ctx, sandboxID)
	if err != nil {
		return Sandbox{}, User{}, err
	}
	if sb.State != StateRunning {
		return Sandbox{}, User{}, fmt.Errorf("%w: a sandbox não está rodando", ErrConflict)
	}
	owner, err := s.store.GetUser(ctx, sb.OwnerID)
	if err == nil {
		err = CheckOperator(owner)
	}
	return sb, owner, err
}

// StartingSandbox é AgentSandbox para o que o agentd busca ao partir: a sandbox
// ainda está sendo criada ou retomada.
func (s *Service) StartingSandbox(ctx context.Context, sandboxID string) (Sandbox, User, error) {
	sb, err := s.store.GetSandbox(ctx, sandboxID)
	if err != nil {
		return Sandbox{}, User{}, err
	}
	if sb.State != StateRunning && sb.State != StateProvisioning && sb.State != StateResuming {
		return Sandbox{}, User{}, fmt.Errorf("%w: a sandbox não está rodando", ErrConflict)
	}
	owner, err := s.store.GetUser(ctx, sb.OwnerID)
	if err == nil {
		err = CheckOperator(owner)
	}
	return sb, owner, err
}

// changeState aplica o evento e roda a operação do provider em segundo plano.
func (s *Service) changeState(ctx context.Context, user User, id string, ev Event, can Action, action string, op func(ctx context.Context, sb Sandbox) error) (Sandbox, error) {
	sb, err := s.Get(ctx, user, can, id)
	if err != nil {
		return Sandbox{}, err
	}
	next, err := Transition(sb.State, ev)
	if err != nil {
		return Sandbox{}, err
	}
	if err := s.store.UpdateSandbox(ctx, id, sb.State, next, "", ""); err != nil {
		return Sandbox{}, err
	}
	s.Audit(ctx, user, action, id, "")
	current := sb // cópia: a goroutine não compartilha a variável devolvida
	s.async(ctx, func(ctx context.Context) {
		start := time.Now()
		err := op(ctx, current)
		s.measure(next, start, err)
		s.finish(ctx, id, next, "", err)
	})
	sb.State = next
	return sb, nil
}

// Suspend para a sandbox, mantendo os volumes. O agentd salva o WIP ao receber o sinal, se a
// sandbox foi criada com SaveWIP.
func (s *Service) Suspend(ctx context.Context, user User, id string) (Sandbox, error) {
	return s.suspend(ctx, user, id, "sandbox.suspend")
}

func (s *Service) suspend(ctx context.Context, user User, id, action string) (Sandbox, error) {
	return s.changeState(ctx, user, id, EventSuspend, SuspendSandbox, action, func(ctx context.Context, sb Sandbox) error {
		return s.prov.Stop(ctx, sb.ProviderRef)
	})
}

// Resume religa a sandbox suspensa (ou tenta de novo uma que falhou).
// Ela volta a trabalhar com a conta do dono, que precisa ainda ter acesso.
func (s *Service) Resume(ctx context.Context, user User, id string) (Sandbox, error) {
	sb, err := s.Get(ctx, user, ResumeSandbox, id)
	if err != nil {
		return Sandbox{}, err
	}
	owner, err := s.store.GetUser(ctx, sb.OwnerID)
	if err == nil {
		err = CheckOperator(owner)
	}
	if err != nil {
		return Sandbox{}, err
	}
	return s.changeState(ctx, user, id, EventResume, ResumeSandbox, "sandbox.resume", func(ctx context.Context, sb Sandbox) error {
		if sb.ProviderRef == "" {
			// Falhou antes de existir: provisiona do zero.
			bp, err := s.blueprints.ByID(ctx, sb.Blueprint)
			if err != nil {
				return err
			}
			spec, err := s.buildSpec(ctx, owner, sb, bp)
			if err != nil {
				return err
			}
			ref, err := s.prov.Create(ctx, spec)
			if err == nil {
				return s.store.UpdateSandbox(ctx, sb.ID, StateResuming, StateResuming, ref, "")
			}
			return err
		}
		return s.prov.Start(ctx, sb.ProviderRef)
	})
}

// Delete remove container e workspace da sandbox. A home do usuário fica.
func (s *Service) Delete(ctx context.Context, user User, id string) error {
	sb, err := s.Get(ctx, user, DeleteSandbox, id)
	if err != nil {
		return err
	}
	if _, err := Transition(sb.State, EventDelete); err != nil {
		return err
	}
	if err := s.store.UpdateSandbox(ctx, id, sb.State, StateDeleting, "", ""); err != nil {
		return err
	}
	s.Audit(ctx, user, "sandbox.delete", id, "")
	s.async(ctx, func(ctx context.Context) {
		start := time.Now()
		err := s.destroy(ctx, sb)
		s.measure(StateDeleting, start, err)
		if err != nil {
			s.finish(ctx, id, StateDeleting, "", err)
			return
		}
		if err := s.store.DeleteSandbox(ctx, id); err != nil {
			s.log.ErrorContext(ctx, "falha ao apagar registro da sandbox", "sandbox", id, "erro", err)
		}
	})
	return nil
}

func (s *Service) destroy(ctx context.Context, sb Sandbox) error {
	if sb.ProviderRef != "" {
		// Parada ordenada primeiro: o agentd usa o SIGTERM para salvar o WIP.
		if err := s.prov.Stop(ctx, sb.ProviderRef); err != nil && !errors.Is(err, provider.ErrNotFound) {
			s.log.WarnContext(ctx, "parada ordenada falhou; removendo mesmo assim", "sandbox", sb.ID, "erro", err)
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
	sbs, err := s.store.ListSandboxes(ctx, Everything)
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
		if err := s.store.UpdateSandbox(ctx, sb.ID, sb.State, state, "", msg); err != nil {
			return err
		}
		s.log.InfoContext(ctx, "sandbox reconciliada", "sandbox", sb.ID, "de", sb.State, "para", state)
	}
	return nil
}

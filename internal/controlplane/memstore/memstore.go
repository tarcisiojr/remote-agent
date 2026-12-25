// Package memstore implementa controlplane.Store em memória, para testes.
package memstore

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"sort"
	"sync"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/authorship"
	"remote-agents/internal/ids"
)

// Store guarda tudo em mapas protegidos por mutex.
type Store struct {
	repoBlueprints map[string]string
	repoBases      []cp.RepoBase
	mu             sync.Mutex
	users          map[string]cp.User
	sessions       map[string]cp.WebLogin
	factors        []factor
	recovery       map[string][]string // por pessoa
	loginSteps     map[string]loginStep
	sandboxes      map[string]cp.Sandbox
	blueprints     map[string]cp.Blueprint
	proposals      map[string]cp.BlueprintProposal // por sandbox
	versions       []cp.BlueprintVersion           // na ordem de criação
	upkeep         map[string]cp.Upkeep            // por blueprint
	runs           []cp.BlueprintRun               // na ordem de criação
	oldWorkspaces  map[string]time.Time            // volumes a apagar, e desde quando
	imageScans     map[string]cp.ImageScan         // por digest
	exceptions     []cp.ImageException             // na ordem de criação
	cleanup        cp.ImageCleanup
	leftovers      map[string]cp.ImageLeftover // por nome
	audit          []cp.AuditEntry
	triggers       map[string]cp.Trigger
	tasks          map[string]cp.Task
	notes          map[string][]time.Time // instruções recentes, por tarefa
	issueActions   map[string]int         // por tarefa
	themes         []cp.Theme
	memories       map[string]cp.Memory
	memoryOn       map[string]bool   // por usuário
	passwords      map[string]string // hash da senha, por conta própria
	logins         []cp.LoginProvider
	localLogin     bool
	limits         *cp.Limits
	retention      *cp.DataRetention
	agents         *cp.AgentSettings
	customAgents   map[string]cp.Agent
	agentLeftovers map[string]bool
	networkRules   map[string]cp.NetworkRule
	networkBlocks  map[string]cp.NetworkBlock
	network        networkState
	links          map[string][]cp.Link                  // por sandbox
	agentAccess    map[string]cp.AgentCredential         // por sandbox
	marks          map[string]map[string]authorship.Mark // por sandbox e sessão
	keyFingerprint string
	connections    map[string]cp.Connection
	codeApps       []cp.CodeApp
	imports        map[string]bool // pessoas com contas antigas a importar
	nextUser       int
	org            cp.Organization
	orgRepos       cp.RepoRule
	teamRepos      map[string]cp.RepoRule
	teams          map[string]cp.Team
	members        map[string]map[string]member // time → pessoa
	loginGroups    map[string]cp.LoginGroups    // por provedor
	groupsNoticeAt map[string]time.Time         // por provedor
	directories    map[string]*directory        // por provedor
	apiTokens      []apiToken
	tokenPolicy    cp.APITokenPolicy
	webhookPolicy  cp.WebhookPolicy
	webhooks       map[string]cp.Webhook
	deliveries     []delivery // na ordem de criação
	lastTeams      map[string]lastTeam
	shares         []cp.SessionShare // na ordem de criação
	suggestions    []cp.Suggestion   // na ordem de criação
	drives         []cp.SessionDrive // na ordem de criação
	handoffs       []cp.Handoff      // na ordem de criação
	briefs         map[string]cp.SandboxBrief
	prompts        map[string]cp.FirstPrompt // por sandbox
	prints         map[string][]savedPrint   // por sandbox, do mais antigo para o mais novo
	printPosts     []cp.PrintPost            // na ordem de criação
	recordings     []*savedRecording         // na ordem de criação
	flowCards      map[cardKey]cp.FlowCard
	reviews        map[string]cp.Review
	agentLogins    map[string][]cp.AgentLogin // por pessoa, na ordem do agente
	fixes          map[string]cp.ChangeFix
	splits         map[string]cp.Split

	// PublicURL é o endereço da interface, para os links dos eventos.
	PublicURL string
	// SSOIssuer é o endereço do SSO da instalação, ou vazio.
	SSOIssuer  string
	profiles   profileData
	usage      usageData
	price      *cp.Price
	budgets    map[string]teamBudget // por time
	variables  map[string]cp.Variable
	mcpServers map[string]cp.MCPServer
	chat       chatData
	mcpLogins  map[string]cp.MCPLogin

	directoryGroups []cp.DirectoryGroup // na ordem de criação
}

// New cria um Store vazio.
func New() *Store {
	return &Store{
		users:     map[string]cp.User{},
		upkeep:    map[string]cp.Upkeep{},
		prompts:   map[string]cp.FirstPrompt{},
		prints:    map[string][]savedPrint{},
		flowCards: map[cardKey]cp.FlowCard{},
		reviews:   map[string]cp.Review{}, agentLogins: map[string][]cp.AgentLogin{},
		fixes:         map[string]cp.ChangeFix{},
		splits:        map[string]cp.Split{},
		sessions:      map[string]cp.WebLogin{},
		sandboxes:     map[string]cp.Sandbox{},
		blueprints:    map[string]cp.Blueprint{},
		proposals:     map[string]cp.BlueprintProposal{},
		oldWorkspaces: map[string]time.Time{},
		triggers:      map[string]cp.Trigger{},
		tasks:         map[string]cp.Task{},
		notes:         map[string][]time.Time{},
		issueActions:  map[string]int{},
		memories:      map[string]cp.Memory{},
		memoryOn:      map[string]bool{},
		passwords:     map[string]string{},
		links:         map[string][]cp.Link{},
		agentAccess:   map[string]cp.AgentCredential{},
		marks:         map[string]map[string]authorship.Mark{},
		connections:   map[string]cp.Connection{},
		imports:       map[string]bool{},
		org:           cp.DefaultOrganization,
		cleanup:       cp.ImageCleanup{Mode: cp.CleanupOff},
		orgRepos:      cp.AllRepos,
		teamRepos:     map[string]cp.RepoRule{},
		teams:         map[string]cp.Team{},
		members:       map[string]map[string]member{},
		tokenPolicy:   cp.DefaultAPITokenPolicy,
		webhooks:      map[string]cp.Webhook{},
		briefs:        map[string]cp.SandboxBrief{},
		lastTeams:     map[string]lastTeam{},
		profiles:      newProfileData(),
		usage:         newUsageData(),
		budgets:       map[string]teamBudget{},
		variables:     map[string]cp.Variable{},
		mcpServers:    map[string]cp.MCPServer{},
		mcpLogins:     map[string]cp.MCPLogin{},
		loginGroups:   map[string]cp.LoginGroups{}, groupsNoticeAt: map[string]time.Time{},
		recovery:    map[string][]string{},
		loginSteps:  map[string]loginStep{},
		directories: map[string]*directory{},
	}
}

var _ cp.Store = (*Store)(nil)

func (s *Store) UpsertUser(_ context.Context, u cp.User) (cp.User, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	u.ExternalRole = u.Role != ""
	for id, existing := range s.users {
		if existing.Subject == u.Subject {
			// O token não tira o papel que um grupo do SCIM deu: quem o tira é o grupo.
			byGroup := existing.Role == cp.RoleAdmin && existing.AdminGroup != "" && s.groupsOf(existing.AdminGroup).GivesAdmin()
			existing.Email, existing.Name, existing.ExternalRole = u.Email, u.Name, u.ExternalRole || byGroup
			if u.ExternalRole && !byGroup && (u.Role == cp.RoleAdmin || !s.lastAdmin(id)) {
				existing.Role, existing.AdminGroup = u.Role, ""
			}
			if !u.LastLoginAt.IsZero() {
				existing.LastLoginAt = u.LastLoginAt
			}
			s.users[id] = existing
			return s.withTeams(existing), nil
		}
	}
	if !u.ExternalRole {
		u.Role = cp.RoleDev
	}
	return s.withTeams(s.addUser(u)), nil
}

func (s *Store) addUser(u cp.User) cp.User {
	s.nextUser++
	u.ID = fmt.Sprintf("00000000-0000-0000-0000-%012d", s.nextUser)
	u.CreatedAt = time.Now().UTC()
	s.users[u.ID] = u
	return u
}

func (s *Store) GetUser(_ context.Context, id string) (cp.User, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	u, ok := s.users[id]
	if !ok {
		return cp.User{}, cp.ErrNotFound
	}
	return s.withTeams(u), nil
}

func (s *Store) CreateSandbox(_ context.Context, sb cp.Sandbox, quota cp.Quota) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.createSandbox(sb, quota)
}

// createSandbox confere a cota e grava a sandbox; quem chama tem a trava.
func (s *Store) createSandbox(sb cp.Sandbox, quota cp.Quota) error {
	if _, ok := s.sandboxes[sb.ID]; ok {
		return cp.ErrConflict
	}
	if err := s.checkTeam(sb.TeamID, sb.OwnerID); err != nil {
		return err
	}
	if err := s.checkQuota(sb.OwnerID, quota); err != nil {
		return err
	}
	if err := s.checkTeamQuota(sb.TeamID, quota); err != nil {
		return err
	}
	now := time.Now().UTC()
	sb.CreatedAt, sb.UpdatedAt = now, now
	s.setSandbox(sb)
	s.emit(cp.SandboxFacts(nil, &sb))
	return nil
}

func (s *Store) ClaimWarmSandbox(_ context.Context, pool, blueprint, connectionID string, running int) (cp.Sandbox, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var found *cp.Sandbox
	for _, sb := range s.sandboxes {
		ready := sb.State == cp.StateRunning || sb.State == cp.StateSuspended
		if pool == "" || sb.Pool != pool || sb.Blueprint != blueprint || sb.ConnectionID != connectionID || !ready {
			continue
		}
		if t, ok := s.triggers[pool]; ok && t.TeamID != sb.TeamID {
			continue
		}
		if found == nil || sb.CreatedAt.Before(found.CreatedAt) || sb.CreatedAt.Equal(found.CreatedAt) && sb.ID < found.ID {
			found = &sb
		}
	}
	if found == nil {
		return cp.Sandbox{}, cp.ErrNotFound
	}
	if err := s.checkQuota(found.OwnerID, cp.Quota{Running: running}); err != nil {
		return cp.Sandbox{}, err
	}
	if err := s.checkTeamQuota(found.TeamID, cp.Quota{}); err != nil {
		return cp.Sandbox{}, err
	}
	reserve := *found
	found.Pool, found.UpdatedAt = "", time.Now().UTC()
	s.setSandbox(*found)
	s.emit(cp.SandboxFacts(&reserve, found))
	return *found, nil
}

func (s *Store) SetSandboxTitle(_ context.Context, id, title string, byUser bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	sb, ok := s.sandboxes[id]
	if !ok {
		return cp.ErrNotFound
	}
	sb.Title, sb.TitleByUser = title, byUser
	s.sandboxes[id] = sb
	return nil
}

func (s *Store) GetSandbox(_ context.Context, id string) (cp.Sandbox, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	sb, ok := s.sandboxes[id]
	if !ok {
		return cp.Sandbox{}, cp.ErrNotFound
	}
	return sb, nil
}

func (s *Store) ListSandboxes(_ context.Context, reach cp.Reach) ([]cp.Sandbox, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []cp.Sandbox{}
	for _, sb := range s.sandboxes {
		if reach.Includes(sb.Resource()) {
			out = append(out, sb)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.Before(out[j].CreatedAt) || out[i].ID < out[j].ID })
	return out, nil
}

func (s *Store) UpdateSandbox(_ context.Context, id string, from, to cp.SandboxState, providerRef, lastError string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.changeState(id, from, to, providerRef, lastError)
}

func (s *Store) DeleteSandbox(_ context.Context, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	last, ok := s.sandboxes[id]
	if !ok {
		return cp.ErrNotFound
	}
	delete(s.sandboxes, id)
	delete(s.proposals, id)
	s.dropShares(func(o cp.SessionShare) bool { return o.SandboxID == id })
	s.drives = slices.DeleteFunc(s.drives, func(d cp.SessionDrive) bool { return d.SandboxID == id })
	s.dropHandoffs(func(h cp.Handoff) bool { return h.SandboxID == id })
	delete(s.briefs, id)
	delete(s.prompts, id)
	delete(s.links, id)
	delete(s.prints, id)
	s.chat.threads = slices.DeleteFunc(s.chat.threads, func(t cp.ChatThread) bool { return t.SandboxID == id })
	s.printPosts = slices.DeleteFunc(s.printPosts, func(p cp.PrintPost) bool { return p.SandboxID == id })
	delete(s.agentAccess, id)
	delete(s.marks, id)
	s.keepTeam(id, last.TeamID)
	s.dropUsage(id)
	s.emit(cp.SandboxFacts(&last, nil))
	delete(s.profiles.sandboxes, id)
	return nil
}

func (s *Store) CreateBlueprint(_ context.Context, b cp.Blueprint) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.blueprints[b.ID]; ok {
		return cp.ErrConflict
	}
	if err := s.checkTeam(b.TeamID, b.CreatedBy); err != nil {
		return err
	}
	b.CreatedAt = time.Now().UTC()
	if b.Network != nil {
		s.network.putList(cp.NetworkList{BlueprintID: b.ID, Hosts: b.Network, UpdatedBy: b.CreatedBy, UpdatedAt: b.CreatedAt})
		b.Network = nil
	}
	s.blueprints[b.ID] = b
	return nil
}

func (s *Store) ListBlueprints(_ context.Context) ([]cp.Blueprint, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []cp.Blueprint{}
	for _, b := range s.blueprints {
		out = append(out, b)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

// RepoBlueprint é o blueprint do modo automático no repositório da pessoa.
func (s *Store) RepoBlueprint(_ context.Context, ownerID, repo string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	id, ok := s.repoBlueprints[ownerID+"|"+repo]
	if !ok {
		return "", cp.ErrNotFound
	}
	return id, nil
}

// SetRepoBlueprint troca o blueprint do modo automático no repositório.
func (s *Store) SetRepoBlueprint(_ context.Context, ownerID, repo, blueprintID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.repoBlueprints == nil {
		s.repoBlueprints = map[string]string{}
	}
	s.repoBlueprints[ownerID+"|"+repo] = blueprintID
	return nil
}

// ListRepoBases devolve as bases de repositório, da mais nova para a mais antiga.
func (s *Store) ListRepoBases(context.Context) ([]cp.RepoBase, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := slices.Clone(s.repoBases)
	slices.SortStableFunc(out, func(a, b cp.RepoBase) int { return b.CreatedAt.Compare(a.CreatedAt) })
	return out, nil
}

// SaveRepoBase cria a base ou atualiza o uso dela.
func (s *Store) SaveRepoBase(_ context.Context, b cp.RepoBase) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if i := slices.IndexFunc(s.repoBases, func(x cp.RepoBase) bool { return x.Volume == b.Volume }); i >= 0 {
		s.repoBases[i].UsedAt = b.UsedAt
		return nil
	}
	s.repoBases = append(s.repoBases, b)
	return nil
}

// DeleteRepoBase esquece uma base; o volume é de quem chama.
func (s *Store) DeleteRepoBase(_ context.Context, volume string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.repoBases = slices.DeleteFunc(s.repoBases, func(x cp.RepoBase) bool { return x.Volume == volume })
	return nil
}

func (s *Store) CreateTheme(_ context.Context, t cp.Theme) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.themeIndex(t.ID) >= 0 {
		return cp.ErrConflict
	}
	t.Active, t.CreatedAt = false, time.Now().UTC()
	s.themes = append(s.themes, t)
	return nil
}

func (s *Store) themeIndex(id string) int {
	return slices.IndexFunc(s.themes, func(t cp.Theme) bool { return t.ID == id })
}

func (s *Store) GetTheme(_ context.Context, id string) (cp.Theme, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if i := s.themeIndex(id); i >= 0 {
		return s.themes[i], nil
	}
	return cp.Theme{}, cp.ErrNotFound
}

func (s *Store) ActiveTheme(_ context.Context) (cp.Theme, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, t := range s.themes {
		if t.Active {
			return t, nil
		}
	}
	return cp.Theme{}, cp.ErrNotFound
}

func (s *Store) ListThemes(_ context.Context) ([]cp.Theme, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := append([]cp.Theme{}, s.themes...)
	slices.Reverse(out)
	return out, nil
}

func (s *Store) ActivateTheme(_ context.Context, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if id != "" && s.themeIndex(id) < 0 {
		return cp.ErrNotFound
	}
	for i := range s.themes {
		s.themes[i].Active = s.themes[i].ID == id
	}
	return nil
}

func (s *Store) DeleteTheme(_ context.Context, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := s.themeIndex(id)
	if i < 0 {
		return cp.ErrNotFound
	}
	if s.themes[i].Active {
		return cp.ErrConflict
	}
	s.themes = slices.Delete(s.themes, i, i+1)
	return nil
}

func (s *Store) AppendAudit(ctx context.Context, e cp.AuditEntry) error {
	if err := ctx.Err(); err != nil { // como o banco: quem foi embora não grava
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.appendAudit(e)
	return nil
}

// appendAudit grava o registro e o evento dele.
func (s *Store) appendAudit(e cp.AuditEntry) {
	e.ID = ids.New("aud-")
	if e.At.IsZero() {
		e.At = time.Now().UTC()
		// Duas entradas no mesmo instante ficariam em ordem sorteada, já que o
		// desempate é pelo ID: o relógio da auditoria só anda para a frente.
		if n := len(s.audit); n > 0 && !e.At.After(s.audit[n-1].At) {
			e.At = s.audit[n-1].At.Add(time.Microsecond)
		}
	}
	s.audit = append(s.audit, e)
	s.emit([]cp.Fact{cp.AuditFact(e)})
}

func (s *Store) recentAudit(limit int, match func(cp.AuditEntry) bool) []cp.AuditEntry {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []cp.AuditEntry{}
	for i := len(s.audit) - 1; i >= 0 && len(out) < limit; i-- {
		if match(s.audit[i]) {
			out = append(out, s.audit[i])
		}
	}
	return out
}

func (s *Store) CreateTrigger(_ context.Context, t cp.Trigger) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.triggers[t.ID]; ok {
		return cp.ErrConflict
	}
	if err := s.checkTeam(t.TeamID, t.OwnerID); err != nil {
		return err
	}
	var err error
	if t.OwnVariables, err = t.OwnVariables.Clean(); err != nil {
		return err
	}
	t.CreatedAt, t.WaitDays = time.Now().UTC(), cp.WaitDaysOr(t.WaitDays)
	if t.AllowedUsers == nil {
		t.AllowedUsers = []string{} // o banco não guarda nulo
	}
	s.triggers[t.ID] = t
	return nil
}

func (s *Store) GetTrigger(_ context.Context, id string) (cp.Trigger, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.triggers[id]
	if !ok {
		return cp.Trigger{}, cp.ErrNotFound
	}
	return t, nil
}

func (s *Store) ListTriggers(_ context.Context, reach cp.Reach) ([]cp.Trigger, error) {
	return s.listTriggers(func(t cp.Trigger) bool { return reach.Includes(t.Resource()) })
}

func (s *Store) DueSchedules(_ context.Context, now time.Time) ([]cp.Trigger, error) {
	return s.listTriggers(func(t cp.Trigger) bool { return t.NextRunAt != nil && !t.NextRunAt.After(now) })
}

func (s *Store) AdvanceSchedule(_ context.Context, id string, from, to time.Time) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.triggers[id]
	if !ok || t.NextRunAt == nil || !t.NextRunAt.Equal(from) {
		return false, nil
	}
	t.NextRunAt = &to
	s.triggers[id] = t
	return true, nil
}

func (s *Store) UpdateSchedule(_ context.Context, old, next cp.Trigger) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.triggers[next.ID]
	if !ok {
		return cp.ErrNotFound
	}
	if t.TeamID != old.TeamID || t.RepoURL != old.RepoURL || t.ConnectionID != old.ConnectionID || t.Blueprint != old.Blueprint || t.PermissionMode != old.PermissionMode || !t.SamePlaybook(old) {
		return cp.ErrConflict
	}
	if err := s.checkTeam(next.TeamID, t.OwnerID); err != nil {
		return err
	}
	if t.TeamID != next.TeamID {
		for _, k := range s.tasks {
			if sb, ok := s.sandboxes[k.SandboxID]; ok && k.TriggerID == t.ID && sb.OwnerID == t.OwnerID {
				sb.TeamID = next.TeamID
				s.setSandbox(sb)
			}
		}
	}
	t.TeamID = next.TeamID
	t.Name, t.RepoURL, t.Blueprint, t.PermissionMode, t.Instructions = next.Name, next.RepoURL, next.Blueprint, next.PermissionMode, next.Instructions
	t.Cron, t.TimeZone, t.NextRunAt, t.Agent = next.Cron, next.TimeZone, next.NextRunAt, next.Agent
	t.Playbook = next.Playbook
	t.ConnectionID = next.ConnectionID
	from := t.OwnVariables
	if old.OwnVariables.Changes(next.OwnVariables) {
		t.OwnVariables = next.OwnVariables
	}
	s.followVariables(t, from)
	s.triggers[t.ID] = t
	if t.ConnectionID != old.ConnectionID {
		s.followConnection(t, old.ConnectionID)
	}
	return nil
}

func (s *Store) listTriggers(match func(cp.Trigger) bool) ([]cp.Trigger, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []cp.Trigger{}
	for _, t := range s.triggers {
		if match(t) {
			out = append(out, t)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

func (s *Store) SetTriggerUsers(_ context.Context, id string, users []string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.triggers[id]
	if !ok {
		return cp.ErrNotFound
	}
	t.AllowedUsers = users
	s.triggers[id] = t
	return nil
}

func (s *Store) SetTriggerInstructions(_ context.Context, old cp.Trigger, text string, p *cp.TriggerPlaybook) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.triggers[old.ID]
	if !ok {
		return cp.ErrNotFound
	}
	if !t.SamePlaybook(old) {
		return cp.ErrConflict
	}
	t.Instructions, t.Playbook = text, p
	s.triggers[t.ID] = t
	return nil
}

func (s *Store) SetTriggerWarm(_ context.Context, id string, warm int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.triggers[id]
	if !ok {
		return cp.ErrNotFound
	}
	t.Warm = warm
	s.triggers[id] = t
	return nil
}

// SetTriggerWaitDays muda o prazo da fila.
func (s *Store) SetTriggerWaitDays(_ context.Context, id string, days int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.triggers[id]
	if !ok {
		return cp.ErrNotFound
	}
	t.WaitDays = days
	s.triggers[id] = t
	return nil
}

func (s *Store) SetTriggerAgent(_ context.Context, id, agent string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.triggers[id]
	if !ok {
		return cp.ErrNotFound
	}
	t.Agent = agent
	s.triggers[id] = t
	return nil
}

func (s *Store) SetTriggerListen(_ context.Context, id, listen, mention string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.triggers[id]
	if !ok {
		return cp.ErrNotFound
	}
	t.Listen, t.Mention = listen, mention
	s.triggers[id] = t
	return nil
}

func (s *Store) MarkSecretDrawn(_ context.Context, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.triggers[id]
	if !ok {
		return cp.ErrNotFound
	}
	t.SecretDrawn = true
	s.triggers[id] = t
	return nil
}

func (s *Store) SetTriggerEvent(_ context.Context, id, result string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.triggers[id]
	if !ok {
		return cp.ErrNotFound
	}
	now := time.Now().UTC()
	t.LastEvent, t.LastEventAt = result, &now
	s.triggers[id] = t
	return nil
}

func (s *Store) DeleteTrigger(_ context.Context, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.triggers[id]
	if !ok {
		return cp.ErrNotFound
	}
	delete(s.triggers, id)
	for _, task := range s.tasks { // saem com ele, como no banco
		if task.TriggerID == id {
			if !cp.TaskEnded(task.State) {
				s.setTaskUsage(task.ID, cp.TaskStopped)
			}
			delete(s.tasks, task.ID)
			delete(s.notes, task.ID)
			delete(s.issueActions, task.ID)
			maps.DeleteFunc(s.fixes, func(_ string, f cp.ChangeFix) bool { return f.TaskID == task.ID })
		}
	}
	maps.DeleteFunc(s.reviews, func(_ string, r cp.Review) bool { return r.TriggerID == id })
	for key := range s.flowCards {
		if key.trigger == id {
			delete(s.flowCards, key)
		}
	}
	s.keepTeam(id, t.TeamID)
	return nil
}

func (s *Store) CreateTask(_ context.Context, t cp.Task) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, existing := range s.tasks {
		if t.IssueIID > 0 && existing.TriggerID == t.TriggerID && existing.IssueIID == t.IssueIID {
			return cp.ErrConflict
		}
	}
	now := time.Now().UTC()
	t.CreatedAt, t.UpdatedAt = now, now
	if t.AskedAt == nil {
		t.AskedAt = &now
	}
	s.tasks[t.ID] = t
	s.linkSandbox(t.SandboxID, t.ID)
	s.countTask(t)
	s.emit(cp.TaskFacts("", t))
	return nil
}

func (s *Store) UpdateTask(_ context.Context, id, sandboxID, session, state, detail string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.tasks[id]
	if !ok {
		return cp.ErrNotFound
	}
	if sandboxID != "" {
		t.SandboxID = sandboxID
		s.linkSandbox(sandboxID, id)
	}
	if session != "" {
		t.Session = session
	}
	before := t.State
	t.State, t.Detail, t.UpdatedAt = state, detail, time.Now().UTC()
	if state != cp.TaskStarting && state != cp.TaskWaiting {
		t.Pending, t.BudgetTold, t.Since, t.Restored = "", nil, nil, false
	}
	s.tasks[id] = t
	s.setTaskUsage(id, state)
	s.emit(cp.TaskFacts(before, t))
	return nil
}

func (s *Store) SetTaskAsk(_ context.Context, id string, ask cp.TaskAsk) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.tasks[id]
	if !ok {
		return cp.ErrNotFound
	}
	at := ask.At.UTC()
	if at.IsZero() {
		at = time.Now().UTC()
	}
	t.RequestedBy = ask.By
	if t.State != cp.TaskWaiting || t.AskedAt == nil || at.After(*t.AskedAt) {
		t.AskedAt = &at
	}
	if t.State != cp.TaskWaiting {
		t.How, t.IssueSum = ask.How, ask.IssueSum
	}
	s.tasks[id] = t
	return nil
}

func (s *Store) TaskRequester(_ context.Context, id string) (string, error) {
	t, err := s.findTask(func(t cp.Task) bool { return t.ID == id })
	return t.RequestedBy, err
}

// linkSandbox guarda na sandbox a tarefa que a abriu.
func (s *Store) linkSandbox(sandboxID, taskID string) {
	if sb, ok := s.sandboxes[sandboxID]; ok {
		sb.OriginTask = taskID
		if t, ok := s.triggers[s.tasks[taskID].TriggerID]; ok { // o dono pode ter mudado o gatilho enquanto ela nascia
			sb.FollowVariables(t.OwnVariables, t.OwnVariables, t.RunsIn(s.tasks[taskID]))
		}
		s.setSandbox(sb)
	}
}

func (s *Store) findTask(match func(cp.Task) bool) (cp.Task, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, t := range s.tasks {
		if match(t) {
			return t, nil
		}
	}
	return cp.Task{}, cp.ErrNotFound
}

// GetTask devolve uma tarefa.
func (s *Store) GetTask(_ context.Context, id string) (cp.Task, error) {
	return s.findTask(func(t cp.Task) bool { return t.ID == id })
}

func (s *Store) FindTaskByBranch(_ context.Context, triggerID, branch string) (cp.Task, error) {
	return s.findTask(func(t cp.Task) bool { return t.TriggerID == triggerID && t.Branch == branch })
}

func (s *Store) FindTaskByIssue(_ context.Context, triggerID string, iid int) (cp.Task, error) {
	return s.findTask(func(t cp.Task) bool { return t.TriggerID == triggerID && t.IssueIID == iid })
}

func (s *Store) ListTasks(_ context.Context, ownerID string) ([]cp.Task, error) {
	return s.listTasks(func(t cp.Task) bool { return ownerID == "" || t.OwnerID == ownerID })
}

func (s *Store) StartingTasks(context.Context) ([]cp.Task, error) {
	return s.listTasks(func(t cp.Task) bool { return t.State == cp.TaskStarting })
}

func (s *Store) CountNote(_ context.Context, taskID string, now time.Time, limit int) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.tasks[taskID]; !ok {
		return false, cp.ErrNotFound
	}
	s.notes[taskID] = slices.DeleteFunc(s.notes[taskID], func(at time.Time) bool { return now.Sub(at) >= time.Hour })
	if len(s.notes[taskID]) >= limit {
		return false, nil
	}
	s.notes[taskID] = append(s.notes[taskID], now)
	s.issueActions[taskID] = 0
	return true, nil
}

func (s *Store) CountIssueAction(_ context.Context, taskID string, limit int) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.tasks[taskID]; !ok {
		return false, cp.ErrNotFound
	}
	if s.issueActions[taskID] >= limit {
		return false, nil
	}
	s.issueActions[taskID]++
	return true, nil
}

func (s *Store) DoneTasks(context.Context) ([]cp.Task, error) {
	return s.listTasks(func(t cp.Task) bool {
		state := s.sandboxes[t.SandboxID].State
		return t.State == cp.TaskDone && (state == cp.StateRunning || state == cp.StateSuspending || state == cp.StateSuspended)
	})
}

func (s *Store) TriggerTasksSince(_ context.Context, triggerID string, since time.Time) ([]cp.Task, error) {
	return s.listTasks(func(t cp.Task) bool { return t.TriggerID == triggerID && t.CreatedAt.After(since) })
}

func (s *Store) listTasks(match func(cp.Task) bool) ([]cp.Task, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []cp.Task{}
	for _, t := range s.tasks {
		if match(t) {
			out = append(out, t)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.After(out[j].CreatedAt) || out[i].ID > out[j].ID })
	return out, nil
}

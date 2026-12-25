package storetest

import (
	"context"
	"errors"
	"sync"
	"time"

	cp "remote-agents/internal/controlplane"
)

// ErrInjected é a falha devolvida pelos métodos marcados em Faulty.
var ErrInjected = errors.New("falha simulada no banco")

// Faulty envolve um Store e faz falhar os métodos escolhidos, para testar o
// que acontece quando o banco cai no meio de uma operação.
type Faulty struct {
	cp.Store
	// Before roda antes de cada método, para mudar algo nesse instante; nil, nada.
	Before func(method string)
	mu     sync.Mutex
	fail   map[string]bool
	after  map[string]int
}

// NewFaulty envolve s sem nenhuma falha ativa.
func NewFaulty(s cp.Store) *Faulty { return &Faulty{Store: s} }

// Fail define quais métodos falham a partir de agora (nenhum = todos funcionam).
func (f *Faulty) Fail(methods ...string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.fail = map[string]bool{}
	for _, m := range methods {
		f.fail[m] = true
	}
}

// FailAfter faz method responder n vezes e falhar dali em diante.
func (f *Faulty) FailAfter(method string, n int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.after = map[string]int{method: n}
}

func (f *Faulty) failing(method string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	if left, ok := f.after[method]; ok {
		f.after[method] = max(0, left-1)
		return left == 0
	}
	return f.fail[method]
}

func run(f *Faulty, method string, op func() error) error {
	if f.Before != nil {
		f.Before(method)
	}
	if f.failing(method) {
		return ErrInjected
	}
	return op()
}

func query[T any](f *Faulty, method string, op func() (T, error)) (T, error) {
	if f.Before != nil {
		f.Before(method)
	}
	if f.failing(method) {
		var zero T
		return zero, ErrInjected
	}
	return op()
}

func (f *Faulty) Limits(ctx context.Context) (*cp.Limits, error) {
	return query(f, "Limits", func() (*cp.Limits, error) { return f.Store.Limits(ctx) })
}

func (f *Faulty) AgentSettings(ctx context.Context) (*cp.AgentSettings, error) {
	return query(f, "AgentSettings", func() (*cp.AgentSettings, error) { return f.Store.AgentSettings(ctx) })
}

func (f *Faulty) ListNetworkRules(ctx context.Context) ([]cp.NetworkRule, error) {
	return query(f, "ListNetworkRules", func() ([]cp.NetworkRule, error) { return f.Store.ListNetworkRules(ctx) })
}

func (f *Faulty) PutNetworkRule(ctx context.Context, r cp.NetworkRule) error {
	return run(f, "PutNetworkRule", func() error { return f.Store.PutNetworkRule(ctx, r) })
}

func (f *Faulty) DeleteNetworkRule(ctx context.Context, host string) error {
	return run(f, "DeleteNetworkRule", func() error { return f.Store.DeleteNetworkRule(ctx, host) })
}

func (f *Faulty) RecordNetworkBlocks(ctx context.Context, blocks []cp.NetworkBlock, since time.Time, max int) error {
	return run(f, "RecordNetworkBlocks", func() error { return f.Store.RecordNetworkBlocks(ctx, blocks, since, max) })
}

func (f *Faulty) ListNetworkBlocks(ctx context.Context) ([]cp.NetworkBlock, error) {
	return query(f, "ListNetworkBlocks", func() ([]cp.NetworkBlock, error) { return f.Store.ListNetworkBlocks(ctx) })
}

func (f *Faulty) SetLimits(ctx context.Context, l *cp.Limits) error {
	return run(f, "SetLimits", func() error { return f.Store.SetLimits(ctx, l) })
}

func (f *Faulty) CustomAgents(ctx context.Context) ([]cp.Agent, error) {
	return query(f, "CustomAgents", func() ([]cp.Agent, error) { return f.Store.CustomAgents(ctx) })
}

func (f *Faulty) SaveCustomAgent(ctx context.Context, a cp.Agent) error {
	return run(f, "SaveCustomAgent", func() error { return f.Store.SaveCustomAgent(ctx, a) })
}

func (f *Faulty) AgentLeftovers(ctx context.Context) ([]string, error) {
	return query(f, "AgentLeftovers", func() ([]string, error) { return f.Store.AgentLeftovers(ctx) })
}

func (f *Faulty) AddAgentLeftover(ctx context.Context, image string) error {
	return run(f, "AddAgentLeftover", func() error { return f.Store.AddAgentLeftover(ctx, image) })
}

func (f *Faulty) DeleteAgentLeftover(ctx context.Context, image string) error {
	return run(f, "DeleteAgentLeftover", func() error { return f.Store.DeleteAgentLeftover(ctx, image) })
}

func (f *Faulty) DeleteCustomAgent(ctx context.Context, id string) error {
	return run(f, "DeleteCustomAgent", func() error { return f.Store.DeleteCustomAgent(ctx, id) })
}

func (f *Faulty) SetAgentSettings(ctx context.Context, a *cp.AgentSettings) error {
	return run(f, "SetAgentSettings", func() error { return f.Store.SetAgentSettings(ctx, a) })
}

func (f *Faulty) UpdateSchedule(ctx context.Context, old, t cp.Trigger) error {
	return run(f, "UpdateSchedule", func() error { return f.Store.UpdateSchedule(ctx, old, t) })
}

func (f *Faulty) DueSchedules(ctx context.Context, now time.Time) ([]cp.Trigger, error) {
	return query(f, "DueSchedules", func() ([]cp.Trigger, error) { return f.Store.DueSchedules(ctx, now) })
}

func (f *Faulty) AdvanceSchedule(ctx context.Context, id string, from, to time.Time) (bool, error) {
	return query(f, "AdvanceSchedule", func() (bool, error) { return f.Store.AdvanceSchedule(ctx, id, from, to) })
}

func (f *Faulty) UpdateTask(ctx context.Context, id, sandboxID, session, state, detail string) error {
	return run(f, "UpdateTask", func() error { return f.Store.UpdateTask(ctx, id, sandboxID, session, state, detail) })
}

func (f *Faulty) SetTaskAsk(ctx context.Context, id string, ask cp.TaskAsk) error {
	return run(f, "SetTaskAsk", func() error { return f.Store.SetTaskAsk(ctx, id, ask) })
}

func (f *Faulty) TaskRequester(ctx context.Context, id string) (string, error) {
	return query(f, "TaskRequester", func() (string, error) { return f.Store.TaskRequester(ctx, id) })
}

func (f *Faulty) ListLinks(ctx context.Context, sandboxID string) ([]cp.Link, error) {
	return query(f, "ListLinks", func() ([]cp.Link, error) { return f.Store.ListLinks(ctx, sandboxID) })
}

func (f *Faulty) PutLink(ctx context.Context, sandboxID string, l cp.Link) error {
	return run(f, "PutLink", func() error { return f.Store.PutLink(ctx, sandboxID, l) })
}

func (f *Faulty) SetLinkState(ctx context.Context, ownerID, url, state string) error {
	return run(f, "SetLinkState", func() error { return f.Store.SetLinkState(ctx, ownerID, url, state) })
}

func (f *Faulty) TargetAudit(ctx context.Context, targets []string, limit int) ([]cp.AuditEntry, error) {
	return query(f, "TargetAudit", func() ([]cp.AuditEntry, error) { return f.Store.TargetAudit(ctx, targets, limit) })
}

func (f *Faulty) SetSandboxTitle(ctx context.Context, id, title string, byUser bool) error {
	return run(f, "SetSandboxTitle", func() error { return f.Store.SetSandboxTitle(ctx, id, title, byUser) })
}

func (f *Faulty) StartingTasks(ctx context.Context) ([]cp.Task, error) {
	return query(f, "StartingTasks", func() ([]cp.Task, error) { return f.Store.StartingTasks(ctx) })
}

func (f *Faulty) CountNote(ctx context.Context, id string, now time.Time, limit int) (bool, error) {
	return query(f, "CountNote", func() (bool, error) { return f.Store.CountNote(ctx, id, now, limit) })
}

func (f *Faulty) CountIssueAction(ctx context.Context, id string, limit int) (bool, error) {
	return query(f, "CountIssueAction", func() (bool, error) { return f.Store.CountIssueAction(ctx, id, limit) })
}

func (f *Faulty) DoneTasks(ctx context.Context) ([]cp.Task, error) {
	return query(f, "DoneTasks", func() ([]cp.Task, error) { return f.Store.DoneTasks(ctx) })
}

func (f *Faulty) UpsertUser(ctx context.Context, u cp.User) (cp.User, error) {
	return query(f, "UpsertUser", func() (cp.User, error) { return f.Store.UpsertUser(ctx, u) })
}

func (f *Faulty) LocalUser(ctx context.Context, subject string) (cp.User, string, error) {
	if f.failing("LocalUser") {
		return cp.User{}, "", ErrInjected
	}
	return f.Store.LocalUser(ctx, subject)
}

func (f *Faulty) SetPassword(ctx context.Context, id, hash string, mustChange, dropAccess bool) (cp.DroppedAccess, error) {
	return query(f, "SetPassword", func() (cp.DroppedAccess, error) { return f.Store.SetPassword(ctx, id, hash, mustChange, dropAccess) })
}

func (f *Faulty) SetUserAccess(ctx context.Context, id string, role cp.Role, disabled bool) error {
	return run(f, "SetUserAccess", func() error { return f.Store.SetUserAccess(ctx, id, role, disabled) })
}

func (f *Faulty) LocalLogin(ctx context.Context) (bool, error) {
	return query(f, "LocalLogin", func() (bool, error) { return f.Store.LocalLogin(ctx) })
}

func (f *Faulty) SetLocalLogin(ctx context.Context, on bool) error {
	return run(f, "SetLocalLogin", func() error { return f.Store.SetLocalLogin(ctx, on) })
}

func (f *Faulty) PutLoginProvider(ctx context.Context, p cp.LoginProvider) error {
	return run(f, "PutLoginProvider", func() error { return f.Store.PutLoginProvider(ctx, p) })
}

func (f *Faulty) ListLoginProviders(ctx context.Context) ([]cp.LoginProvider, error) {
	return query(f, "ListLoginProviders", func() ([]cp.LoginProvider, error) { return f.Store.ListLoginProviders(ctx) })
}

func (f *Faulty) DeleteLoginProvider(ctx context.Context, id string) error {
	return run(f, "DeleteLoginProvider", func() error { return f.Store.DeleteLoginProvider(ctx, id) })
}

func (f *Faulty) GetUser(ctx context.Context, id string) (cp.User, error) {
	return query(f, "GetUser", func() (cp.User, error) { return f.Store.GetUser(ctx, id) })
}

func (f *Faulty) CreateWebLogin(ctx context.Context, token string, l cp.WebLogin) error {
	return run(f, "CreateWebLogin", func() error { return f.Store.CreateWebLogin(ctx, token, l) })
}

func (f *Faulty) RenewWebLogin(ctx context.Context, token string, l cp.WebLogin) error {
	return run(f, "RenewWebLogin", func() error { return f.Store.RenewWebLogin(ctx, token, l) })
}

func (f *Faulty) FindWebLogin(ctx context.Context, token string) (cp.SignedIn, error) {
	return query(f, "FindWebLogin", func() (cp.SignedIn, error) { return f.Store.FindWebLogin(ctx, token) })
}

func (f *Faulty) GetWebLogin(ctx context.Context, id string) (cp.SignedIn, error) {
	return query(f, "GetWebLogin", func() (cp.SignedIn, error) { return f.Store.GetWebLogin(ctx, id) })
}

func (f *Faulty) ListWebLogins(ctx context.Context, userID string) ([]cp.WebLogin, error) {
	return query(f, "ListWebLogins", func() ([]cp.WebLogin, error) { return f.Store.ListWebLogins(ctx, userID) })
}

func (f *Faulty) TouchWebLogin(ctx context.Context, id string, at time.Time) error {
	return run(f, "TouchWebLogin", func() error { return f.Store.TouchWebLogin(ctx, id, at) })
}

func (f *Faulty) SweepWebLogins(ctx context.Context, p cp.LoginPolicy, now time.Time) error {
	return run(f, "SweepWebLogins", func() error { return f.Store.SweepWebLogins(ctx, p, now) })
}

func (f *Faulty) DeleteWebLogins(ctx context.Context, userID string, ids []string) (int, error) {
	return query(f, "DeleteWebLogins", func() (int, error) { return f.Store.DeleteWebLogins(ctx, userID, ids) })
}

func (f *Faulty) CreateSandbox(ctx context.Context, s cp.Sandbox, quota cp.Quota) error {
	return run(f, "CreateSandbox", func() error { return f.Store.CreateSandbox(ctx, s, quota) })
}

func (f *Faulty) GetSandbox(ctx context.Context, id string) (cp.Sandbox, error) {
	return query(f, "GetSandbox", func() (cp.Sandbox, error) { return f.Store.GetSandbox(ctx, id) })
}

func (f *Faulty) ListSandboxes(ctx context.Context, reach cp.Reach) ([]cp.Sandbox, error) {
	return query(f, "ListSandboxes", func() ([]cp.Sandbox, error) { return f.Store.ListSandboxes(ctx, reach) })
}

func (f *Faulty) UpdateSandbox(ctx context.Context, id string, from, to cp.SandboxState, ref, msg string) error {
	return run(f, "UpdateSandbox", func() error { return f.Store.UpdateSandbox(ctx, id, from, to, ref, msg) })
}

func (f *Faulty) SetSandboxDocker(ctx context.Context, id string, docker bool) error {
	return run(f, "SetSandboxDocker", func() error { return f.Store.SetSandboxDocker(ctx, id, docker) })
}

func (f *Faulty) SetSandboxBrowser(ctx context.Context, id string, browser bool) error {
	return run(f, "SetSandboxBrowser", func() error { return f.Store.SetSandboxBrowser(ctx, id, browser) })
}

func (f *Faulty) DeleteSandbox(ctx context.Context, id string) error {
	return run(f, "DeleteSandbox", func() error { return f.Store.DeleteSandbox(ctx, id) })
}

func (f *Faulty) CreateBlueprint(ctx context.Context, b cp.Blueprint) error {
	return run(f, "CreateBlueprint", func() error { return f.Store.CreateBlueprint(ctx, b) })
}

func (f *Faulty) ListRepoBases(ctx context.Context) ([]cp.RepoBase, error) {
	return query(f, "ListRepoBases", func() ([]cp.RepoBase, error) { return f.Store.ListRepoBases(ctx) })
}

func (f *Faulty) SaveRepoBase(ctx context.Context, b cp.RepoBase) error {
	return run(f, "SaveRepoBase", func() error { return f.Store.SaveRepoBase(ctx, b) })
}

func (f *Faulty) DeleteRepoBase(ctx context.Context, volume string) error {
	return run(f, "DeleteRepoBase", func() error { return f.Store.DeleteRepoBase(ctx, volume) })
}

func (f *Faulty) RepoBlueprint(ctx context.Context, owner, repo string) (string, error) {
	return query(f, "RepoBlueprint", func() (string, error) { return f.Store.RepoBlueprint(ctx, owner, repo) })
}

func (f *Faulty) SetRepoBlueprint(ctx context.Context, owner, repo, id string) error {
	return run(f, "SetRepoBlueprint", func() error { return f.Store.SetRepoBlueprint(ctx, owner, repo, id) })
}

func (f *Faulty) ListBlueprints(ctx context.Context) ([]cp.Blueprint, error) {
	return query(f, "ListBlueprints", func() ([]cp.Blueprint, error) { return f.Store.ListBlueprints(ctx) })
}

func (f *Faulty) DeleteBlueprint(ctx context.Context, id string) error {
	return run(f, "DeleteBlueprint", func() error { return f.Store.DeleteBlueprint(ctx, id) })
}

func (f *Faulty) CreateBlueprintVersion(ctx context.Context, v cp.BlueprintVersion) error {
	return run(f, "CreateBlueprintVersion", func() error { return f.Store.CreateBlueprintVersion(ctx, v) })
}

func (f *Faulty) ListBlueprintVersions(ctx context.Context, id string) ([]cp.BlueprintVersion, error) {
	return query(f, "ListBlueprintVersions", func() ([]cp.BlueprintVersion, error) { return f.Store.ListBlueprintVersions(ctx, id) })
}

func (f *Faulty) BlueprintVersionLog(ctx context.Context, id string, version int) (string, error) {
	return query(f, "BlueprintVersionLog", func() (string, error) { return f.Store.BlueprintVersionLog(ctx, id, version) })
}

func (f *Faulty) ReadyBlueprintVersions(ctx context.Context) ([]cp.BlueprintVersion, error) {
	return query(f, "ReadyBlueprintVersions", func() ([]cp.BlueprintVersion, error) { return f.Store.ReadyBlueprintVersions(ctx) })
}

func (f *Faulty) SaveBuild(ctx context.Context, v cp.BlueprintVersion) (bool, error) {
	return query(f, "SaveBuild", func() (bool, error) { return f.Store.SaveBuild(ctx, v) })
}

func (f *Faulty) ImageVersions(ctx context.Context) ([]cp.BlueprintVersion, error) {
	return query(f, "ImageVersions", func() ([]cp.BlueprintVersion, error) { return f.Store.ImageVersions(ctx) })
}

func (f *Faulty) SetBlueprintProof(ctx context.Context, id string, n int, p cp.ImageProof) error {
	return run(f, "SetBlueprintProof", func() error { return f.Store.SetBlueprintProof(ctx, id, n, p) })
}

func (f *Faulty) SetAgentProof(ctx context.Context, id, image string, p cp.ImageProof) error {
	return run(f, "SetAgentProof", func() error { return f.Store.SetAgentProof(ctx, id, image, p) })
}

func (f *Faulty) AddOldWorkspace(ctx context.Context, volume string, since time.Time) error {
	return run(f, "AddOldWorkspace", func() error { return f.Store.AddOldWorkspace(ctx, volume, since) })
}

func (f *Faulty) OldWorkspaces(ctx context.Context, before time.Time) ([]string, error) {
	return query(f, "OldWorkspaces", func() ([]string, error) { return f.Store.OldWorkspaces(ctx, before) })
}

func (f *Faulty) DropOldWorkspace(ctx context.Context, volume string) error {
	return run(f, "DropOldWorkspace", func() error { return f.Store.DropOldWorkspace(ctx, volume) })
}

func (f *Faulty) DeleteAutomaticVersions(ctx context.Context, id string, versions []int) error {
	return run(f, "DeleteAutomaticVersions", func() error { return f.Store.DeleteAutomaticVersions(ctx, id, versions) })
}

func (f *Faulty) DeleteBlueprintVersions(ctx context.Context, id string) error {
	return run(f, "DeleteBlueprintVersions", func() error { return f.Store.DeleteBlueprintVersions(ctx, id) })
}

func (f *Faulty) FailBuildingVersions(ctx context.Context, log string) error {
	return run(f, "FailBuildingVersions", func() error { return f.Store.FailBuildingVersions(ctx, log) })
}

func (f *Faulty) PutProposal(ctx context.Context, p cp.BlueprintProposal) error {
	return run(f, "PutProposal", func() error { return f.Store.PutProposal(ctx, p) })
}

func (f *Faulty) ListProposals(ctx context.Context, owner string) ([]cp.BlueprintProposal, error) {
	return query(f, "ListProposals", func() ([]cp.BlueprintProposal, error) { return f.Store.ListProposals(ctx, owner) })
}

func (f *Faulty) DeleteProposal(ctx context.Context, id string) error {
	return run(f, "DeleteProposal", func() error { return f.Store.DeleteProposal(ctx, id) })
}

func (f *Faulty) AppendAudit(ctx context.Context, e cp.AuditEntry) error {
	return run(f, "AppendAudit", func() error { return f.Store.AppendAudit(ctx, e) })
}

func (f *Faulty) PageAudit(ctx context.Context, q cp.PageQuery) ([]cp.AuditEntry, error) {
	return query(f, "PageAudit", func() ([]cp.AuditEntry, error) { return f.Store.PageAudit(ctx, q) })
}

func (f *Faulty) CreateTheme(ctx context.Context, t cp.Theme) error {
	return run(f, "CreateTheme", func() error { return f.Store.CreateTheme(ctx, t) })
}

func (f *Faulty) ActiveTheme(ctx context.Context) (cp.Theme, error) {
	return query(f, "ActiveTheme", func() (cp.Theme, error) { return f.Store.ActiveTheme(ctx) })
}

func (f *Faulty) ListThemes(ctx context.Context) ([]cp.Theme, error) {
	return query(f, "ListThemes", func() ([]cp.Theme, error) { return f.Store.ListThemes(ctx) })
}

func (f *Faulty) CreateTrigger(ctx context.Context, t cp.Trigger) error {
	return run(f, "CreateTrigger", func() error { return f.Store.CreateTrigger(ctx, t) })
}

func (f *Faulty) ListTriggers(ctx context.Context, reach cp.Reach) ([]cp.Trigger, error) {
	return query(f, "ListTriggers", func() ([]cp.Trigger, error) { return f.Store.ListTriggers(ctx, reach) })
}

func (f *Faulty) SetTriggerUsers(ctx context.Context, id string, users []string) error {
	return run(f, "SetTriggerUsers", func() error { return f.Store.SetTriggerUsers(ctx, id, users) })
}

func (f *Faulty) SetTriggerWarm(ctx context.Context, id string, warm int) error {
	return run(f, "SetTriggerWarm", func() error { return f.Store.SetTriggerWarm(ctx, id, warm) })
}

func (f *Faulty) MarkBudgetTold(ctx context.Context, id string, month time.Time) (bool, error) {
	return query(f, "MarkBudgetTold", func() (bool, error) { return f.Store.MarkBudgetTold(ctx, id, month) })
}

func (f *Faulty) SetTriggerWaitDays(ctx context.Context, id string, days int) error {
	return run(f, "SetTriggerWaitDays", func() error { return f.Store.SetTriggerWaitDays(ctx, id, days) })
}

func (f *Faulty) AddPending(ctx context.Context, id, text string) (bool, error) {
	return query(f, "AddPending", func() (bool, error) { return f.Store.AddPending(ctx, id, text) })
}

func (f *Faulty) ConfirmWaiting(ctx context.Context, id string) (bool, error) {
	return query(f, "ConfirmWaiting", func() (bool, error) { return f.Store.ConfirmWaiting(ctx, id) })
}

func (f *Faulty) WaitingTasks(ctx context.Context) ([]cp.Task, error) {
	return query(f, "WaitingTasks", func() ([]cp.Task, error) { return f.Store.WaitingTasks(ctx) })
}

func (f *Faulty) CancelWaiting(ctx context.Context, id, detail string) (cp.Task, error) {
	return query(f, "CancelWaiting", func() (cp.Task, error) { return f.Store.CancelWaiting(ctx, id, detail) })
}

func (f *Faulty) SetWaitingDetail(ctx context.Context, id, from string, to cp.Wait) (bool, error) {
	var ok bool
	err := run(f, "SetWaitingDetail", func() (err error) {
		ok, err = f.Store.SetWaitingDetail(ctx, id, from, to)
		return err
	})
	return ok, err
}

func (f *Faulty) ClaimWarmSandbox(ctx context.Context, pool, blueprint, connectionID string, running int) (cp.Sandbox, error) {
	var sb cp.Sandbox
	err := run(f, "ClaimWarmSandbox", func() (err error) {
		sb, err = f.Store.ClaimWarmSandbox(ctx, pool, blueprint, connectionID, running)
		return err
	})
	return sb, err
}

func (f *Faulty) SetTriggerAgent(ctx context.Context, id, agent string) error {
	return run(f, "SetTriggerAgent", func() error { return f.Store.SetTriggerAgent(ctx, id, agent) })
}

func (f *Faulty) SetTriggerListen(ctx context.Context, id, listen, mention string) error {
	return run(f, "SetTriggerListen", func() error { return f.Store.SetTriggerListen(ctx, id, listen, mention) })
}

func (f *Faulty) SetTriggerInstructions(ctx context.Context, old cp.Trigger, text string, p *cp.TriggerPlaybook) error {
	return run(f, "SetTriggerInstructions", func() error { return f.Store.SetTriggerInstructions(ctx, old, text, p) })
}

func (f *Faulty) MemoryEnabled(ctx context.Context, userID string) (bool, error) {
	return query(f, "MemoryEnabled", func() (bool, error) { return f.Store.MemoryEnabled(ctx, userID) })
}

func (f *Faulty) SetMemoryEnabled(ctx context.Context, userID string, on bool) error {
	return run(f, "SetMemoryEnabled", func() error { return f.Store.SetMemoryEnabled(ctx, userID, on) })
}

func (f *Faulty) CreateMemory(ctx context.Context, m cp.Memory) error {
	return run(f, "CreateMemory", func() error { return f.Store.CreateMemory(ctx, m) })
}

func (f *Faulty) ListMemories(ctx context.Context, reach cp.Reach) ([]cp.Memory, error) {
	return query(f, "ListMemories", func() ([]cp.Memory, error) { return f.Store.ListMemories(ctx, reach) })
}

func (f *Faulty) DeleteMemory(ctx context.Context, owner, id string) error {
	return run(f, "DeleteMemory", func() error { return f.Store.DeleteMemory(ctx, owner, id) })
}

func (f *Faulty) SetTriggerEvent(ctx context.Context, id, result string) error {
	return run(f, "SetTriggerEvent", func() error { return f.Store.SetTriggerEvent(ctx, id, result) })
}

func (f *Faulty) TriggerTasksSince(ctx context.Context, id string, since time.Time) ([]cp.Task, error) {
	return query(f, "TriggerTasksSince", func() ([]cp.Task, error) { return f.Store.TriggerTasksSince(ctx, id, since) })
}

func (f *Faulty) DeleteTrigger(ctx context.Context, id string) error {
	return run(f, "DeleteTrigger", func() error { return f.Store.DeleteTrigger(ctx, id) })
}

func (f *Faulty) CreateTask(ctx context.Context, t cp.Task) error {
	return run(f, "CreateTask", func() error { return f.Store.CreateTask(ctx, t) })
}

func (f *Faulty) PageTasks(ctx context.Context, reach cp.Reach, q cp.PageQuery) ([]cp.Task, error) {
	return query(f, "PageTasks", func() ([]cp.Task, error) { return f.Store.PageTasks(ctx, reach, q) })
}

func (f *Faulty) ListTasks(ctx context.Context, owner string) ([]cp.Task, error) {
	return query(f, "ListTasks", func() ([]cp.Task, error) { return f.Store.ListTasks(ctx, owner) })
}

func (f *Faulty) FindTaskByBranch(ctx context.Context, triggerID, branch string) (cp.Task, error) {
	return query(f, "FindTaskByBranch", func() (cp.Task, error) { return f.Store.FindTaskByBranch(ctx, triggerID, branch) })
}

func (f *Faulty) GetMemory(ctx context.Context, id string) (cp.Memory, error) {
	return query(f, "GetMemory", func() (cp.Memory, error) { return f.Store.GetMemory(ctx, id) })
}

func (f *Faulty) OrganizationRepos(ctx context.Context) (cp.RepoRule, error) {
	return query(f, "OrganizationRepos", func() (cp.RepoRule, error) { return f.Store.OrganizationRepos(ctx) })
}

func (f *Faulty) SetOrganizationRepos(ctx context.Context, old, r cp.RepoRule) error {
	return run(f, "SetOrganizationRepos", func() error { return f.Store.SetOrganizationRepos(ctx, old, r) })
}

func (f *Faulty) TeamRepos(ctx context.Context, id string) (cp.RepoRule, error) {
	return query(f, "TeamRepos", func() (cp.RepoRule, error) { return f.Store.TeamRepos(ctx, id) })
}

func (f *Faulty) SetTeamRepos(ctx context.Context, id string, old, r cp.RepoRule) error {
	return run(f, "SetTeamRepos", func() error { return f.Store.SetTeamRepos(ctx, id, old, r) })
}

func (f *Faulty) Organization(ctx context.Context) (cp.Organization, error) {
	return query(f, "Organization", func() (cp.Organization, error) { return f.Store.Organization(ctx) })
}

func (f *Faulty) SetOrganization(ctx context.Context, o cp.Organization) error {
	return run(f, "SetOrganization", func() error { return f.Store.SetOrganization(ctx, o) })
}

func (f *Faulty) SecurityRules(ctx context.Context) (cp.SecurityRules, error) {
	return query(f, "SecurityRules", func() (cp.SecurityRules, error) { return f.Store.SecurityRules(ctx) })
}

func (f *Faulty) SetSecurityRules(ctx context.Context, r cp.SecurityRules, seen string, audit cp.AuditEntry) error {
	return run(f, "SetSecurityRules", func() error { return f.Store.SetSecurityRules(ctx, r, seen, audit) })
}

func (f *Faulty) CreateTeam(ctx context.Context, t cp.Team) error {
	return run(f, "CreateTeam", func() error { return f.Store.CreateTeam(ctx, t) })
}

func (f *Faulty) UpdateTeam(ctx context.Context, t cp.Team) error {
	return run(f, "UpdateTeam", func() error { return f.Store.UpdateTeam(ctx, t) })
}

func (f *Faulty) GetTeam(ctx context.Context, id string) (cp.Team, error) {
	return query(f, "GetTeam", func() (cp.Team, error) { return f.Store.GetTeam(ctx, id) })
}

func (f *Faulty) ListTeams(ctx context.Context) ([]cp.Team, error) {
	return query(f, "ListTeams", func() ([]cp.Team, error) { return f.Store.ListTeams(ctx) })
}

func (f *Faulty) DeleteTeam(ctx context.Context, id string) error {
	return run(f, "DeleteTeam", func() error { return f.Store.DeleteTeam(ctx, id) })
}

func (f *Faulty) ListMembers(ctx context.Context, teamID string) ([]cp.Member, error) {
	return query(f, "ListMembers", func() ([]cp.Member, error) { return f.Store.ListMembers(ctx, teamID) })
}

func (f *Faulty) AddMember(ctx context.Context, teamID, userID string, role cp.TeamRole) error {
	return run(f, "AddMember", func() error { return f.Store.AddMember(ctx, teamID, userID, role) })
}

func (f *Faulty) SetMemberRole(ctx context.Context, teamID, userID string, role cp.TeamRole) error {
	return run(f, "SetMemberRole", func() error { return f.Store.SetMemberRole(ctx, teamID, userID, role) })
}

func (f *Faulty) RemoveMember(ctx context.Context, teamID, userID string) error {
	return run(f, "RemoveMember", func() error { return f.Store.RemoveMember(ctx, teamID, userID) })
}

func (f *Faulty) UpdateMemory(ctx context.Context, m cp.Memory) error {
	return run(f, "UpdateMemory", func() error { return f.Store.UpdateMemory(ctx, m) })
}

func (f *Faulty) ListConnections(ctx context.Context, ownerID string) ([]cp.Connection, error) {
	return query(f, "ListConnections", func() ([]cp.Connection, error) { return f.Store.ListConnections(ctx, ownerID) })
}

func (f *Faulty) TeamConnections(ctx context.Context, teamID string) ([]cp.Connection, error) {
	return query(f, "TeamConnections", func() ([]cp.Connection, error) { return f.Store.TeamConnections(ctx, teamID) })
}

func (f *Faulty) PersonalConnectionExists(ctx context.Context, baseURL, username string) (bool, error) {
	return query(f, "PersonalConnectionExists", func() (bool, error) { return f.Store.PersonalConnectionExists(ctx, baseURL, username) })
}

func (f *Faulty) GetConnection(ctx context.Context, id string) (cp.Connection, error) {
	return query(f, "GetConnection", func() (cp.Connection, error) { return f.Store.GetConnection(ctx, id) })
}

func (f *Faulty) CreateConnection(ctx context.Context, c cp.Connection, limit int) error {
	return run(f, "CreateConnection", func() error { return f.Store.CreateConnection(ctx, c, limit) })
}

func (f *Faulty) UpdateConnection(ctx context.Context, old, c cp.Connection) error {
	return run(f, "UpdateConnection", func() error { return f.Store.UpdateConnection(ctx, old, c) })
}

func (f *Faulty) DeleteConnection(ctx context.Context, id string) error {
	return run(f, "DeleteConnection", func() error { return f.Store.DeleteConnection(ctx, id) })
}

func (f *Faulty) CodeApps(ctx context.Context) ([]cp.CodeApp, error) {
	return query(f, "CodeApps", func() ([]cp.CodeApp, error) { return f.Store.CodeApps(ctx) })
}

func (f *Faulty) CreateCodeApp(ctx context.Context, a cp.CodeApp) error {
	return run(f, "CreateCodeApp", func() error { return f.Store.CreateCodeApp(ctx, a) })
}

func (f *Faulty) SetCodeAppSlug(ctx context.Context, id, slug string) error {
	return run(f, "SetCodeAppSlug", func() error { return f.Store.SetCodeAppSlug(ctx, id, slug) })
}

func (f *Faulty) SetCodeAppKey(ctx context.Context, id, slug string) error {
	return run(f, "SetCodeAppKey", func() error { return f.Store.SetCodeAppKey(ctx, id, slug) })
}

func (f *Faulty) AppRobots(ctx context.Context) ([]cp.Connection, error) {
	return query(f, "AppRobots", func() ([]cp.Connection, error) { return f.Store.AppRobots(ctx) })
}

func (f *Faulty) DeleteCodeApp(ctx context.Context, id string) ([]cp.Connection, error) {
	return query(f, "DeleteCodeApp", func() ([]cp.Connection, error) { return f.Store.DeleteCodeApp(ctx, id) })
}

func (f *Faulty) CodeAppUses(ctx context.Context) (map[string]int, error) {
	return query(f, "CodeAppUses", func() (map[string]int, error) { return f.Store.CodeAppUses(ctx) })
}

func (f *Faulty) SetReconnect(ctx context.Context, connectionID, appID, reason string) (bool, error) {
	return query(f, "SetReconnect", func() (bool, error) { return f.Store.SetReconnect(ctx, connectionID, appID, reason) })
}

func (f *Faulty) GrantInUse(ctx context.Context, appID, username string) (bool, error) {
	return query(f, "GrantInUse", func() (bool, error) { return f.Store.GrantInUse(ctx, appID, username) })
}

func (f *Faulty) PendingImports(ctx context.Context) ([]string, error) {
	return query(f, "PendingImports", func() ([]string, error) { return f.Store.PendingImports(ctx) })
}

func (f *Faulty) FinishImport(ctx context.Context, userID string) error {
	return run(f, "FinishImport", func() error { return f.Store.FinishImport(ctx, userID) })
}

func (f *Faulty) SetSandboxConnection(ctx context.Context, id, from, to string) error {
	return run(f, "SetSandboxConnection", func() error { return f.Store.SetSandboxConnection(ctx, id, from, to) })
}

func (f *Faulty) SetTriggerConnection(ctx context.Context, id, from, to string) error {
	return run(f, "SetTriggerConnection", func() error { return f.Store.SetTriggerConnection(ctx, id, from, to) })
}

func (f *Faulty) ListUsers(ctx context.Context) ([]cp.User, error) {
	return query(f, "ListUsers", func() ([]cp.User, error) { return f.Store.ListUsers(ctx) })
}

func (f *Faulty) AgentCredential(ctx context.Context, sandboxID string) (cp.AgentCredential, error) {
	return query(f, "AgentCredential", func() (cp.AgentCredential, error) { return f.Store.AgentCredential(ctx, sandboxID) })
}

func (f *Faulty) UpdateAgentCredential(ctx context.Context, sandboxID string, change func(cp.AgentCredential) cp.AgentCredential) error {
	return run(f, "UpdateAgentCredential", func() error { return f.Store.UpdateAgentCredential(ctx, sandboxID, change) })
}

func (f *Faulty) AdoptBootTokens(ctx context.Context, keyID string) error {
	return run(f, "AdoptBootTokens", func() error { return f.Store.AdoptBootTokens(ctx, keyID) })
}

func (f *Faulty) MarkSecretDrawn(ctx context.Context, id string) error {
	return run(f, "MarkSecretDrawn", func() error { return f.Store.MarkSecretDrawn(ctx, id) })
}

func (f *Faulty) KeyFingerprint(ctx context.Context) (string, error) {
	return query(f, "KeyFingerprint", func() (string, error) { return f.Store.KeyFingerprint(ctx) })
}

func (f *Faulty) SetKeyFingerprint(ctx context.Context, fingerprint string) error {
	return run(f, "SetKeyFingerprint", func() error { return f.Store.SetKeyFingerprint(ctx, fingerprint) })
}

func (f *Faulty) PutSessionMark(ctx context.Context, m cp.SessionMark) error {
	return run(f, "PutSessionMark", func() error { return f.Store.PutSessionMark(ctx, m) })
}

func (f *Faulty) SessionMarks(ctx context.Context, sandboxIDs []string) ([]cp.SessionMark, error) {
	return query(f, "SessionMarks", func() ([]cp.SessionMark, error) { return f.Store.SessionMarks(ctx, sandboxIDs) })
}

func (f *Faulty) PutSessionShares(ctx context.Context, shares []cp.SessionShare, limit int) ([]cp.SessionShare, error) {
	return query(f, "PutSessionShares", func() ([]cp.SessionShare, error) { return f.Store.PutSessionShares(ctx, shares, limit) })
}

func (f *Faulty) SetSharePart(ctx context.Context, id string, p cp.SharePart, team *string, port int) (bool, error) {
	return query(f, "SetSharePart", func() (bool, error) { return f.Store.SetSharePart(ctx, id, p, team, port) })
}

func (f *Faulty) SessionShares(ctx context.Context, filter cp.ShareFilter) ([]cp.SessionShare, error) {
	return query(f, "SessionShares", func() ([]cp.SessionShare, error) { return f.Store.SessionShares(ctx, filter) })
}

func (f *Faulty) DeleteSessionShares(ctx context.Context, filter cp.ShareFilter) ([]cp.SessionShare, error) {
	return query(f, "DeleteSessionShares", func() ([]cp.SessionShare, error) { return f.Store.DeleteSessionShares(ctx, filter) })
}

func (f *Faulty) PutSessionDrive(ctx context.Context, d cp.SessionDrive) (cp.SessionDrive, error) {
	return query(f, "PutSessionDrive", func() (cp.SessionDrive, error) { return f.Store.PutSessionDrive(ctx, d) })
}

func (f *Faulty) SessionDrives(ctx context.Context, filter cp.DriveFilter) ([]cp.SessionDrive, error) {
	return query(f, "SessionDrives", func() ([]cp.SessionDrive, error) { return f.Store.SessionDrives(ctx, filter) })
}

func (f *Faulty) MarkDriveTyped(ctx context.Context, id string, at time.Time) error {
	return run(f, "MarkDriveTyped", func() error { return f.Store.MarkDriveTyped(ctx, id, at) })
}

func (f *Faulty) EndSessionDrives(ctx context.Context, filter cp.DriveFilter, at time.Time, reason string) ([]cp.SessionDrive, error) {
	return query(f, "EndSessionDrives", func() ([]cp.SessionDrive, error) { return f.Store.EndSessionDrives(ctx, filter, at, reason) })
}

func (f *Faulty) SandboxDrivers(ctx context.Context, sandboxID string) ([]cp.User, error) {
	return query(f, "SandboxDrivers", func() ([]cp.User, error) { return f.Store.SandboxDrivers(ctx, sandboxID) })
}

func (f *Faulty) CopySandboxDrivers(ctx context.Context, from, to string, at time.Time) error {
	return run(f, "CopySandboxDrivers", func() error { return f.Store.CopySandboxDrivers(ctx, from, to, at) })
}

func (f *Faulty) SetSandboxResources(ctx context.Context, id string, cpus, memoryMB int) error {
	return run(f, "SetSandboxResources", func() error { return f.Store.SetSandboxResources(ctx, id, cpus, memoryMB) })
}

func (f *Faulty) SetWebEditorResources(ctx context.Context, id string, cpus, memoryMB int) error {
	return run(f, "SetWebEditorResources", func() error { return f.Store.SetWebEditorResources(ctx, id, cpus, memoryMB) })
}

func (f *Faulty) StartUsage(ctx context.Context) (time.Time, error) {
	return query(f, "StartUsage", func() (time.Time, error) { return f.Store.StartUsage(ctx) })
}

func (f *Faulty) EndRun(ctx context.Context, sandboxID string, at time.Time) error {
	return run(f, "EndRun", func() error { return f.Store.EndRun(ctx, sandboxID, at) })
}

func (f *Faulty) BeatUsage(ctx context.Context) error {
	return run(f, "BeatUsage", func() error { return f.Store.BeatUsage(ctx) })
}

func (f *Faulty) DataRetention(ctx context.Context) (*cp.DataRetention, error) {
	return query(f, "DataRetention", func() (*cp.DataRetention, error) { return f.Store.DataRetention(ctx) })
}

func (f *Faulty) SetDataRetention(ctx context.Context, r cp.DataRetention, change cp.AuditEntry) error {
	return run(f, "SetDataRetention", func() error { return f.Store.SetDataRetention(ctx, r, change) })
}

func (f *Faulty) CountExpired(ctx context.Context, before map[cp.ExpiredKind]time.Time) (map[cp.ExpiredKind]int, error) {
	return query(f, "CountExpired", func() (map[cp.ExpiredKind]int, error) { return f.Store.CountExpired(ctx, before) })
}

func (f *Faulty) PurgeExpired(ctx context.Context, kind cp.ExpiredKind, before time.Time, limit int, revision int64, note func(n int) cp.AuditEntry) (int, error) {
	return query(f, "PurgeExpired:"+string(kind), func() (int, error) { return f.Store.PurgeExpired(ctx, kind, before, limit, revision, note) })
}

func (f *Faulty) TeamsTime(ctx context.Context, from, to time.Time) (map[string]cp.UsageTime, error) {
	return query(f, "TeamsTime", func() (map[string]cp.UsageTime, error) { return f.Store.TeamsTime(ctx, from, to) })
}

func (f *Faulty) SandboxTime(ctx context.Context, sandboxID string) (cp.UsageTime, error) {
	return query(f, "SandboxTime", func() (cp.UsageTime, error) { return f.Store.SandboxTime(ctx, sandboxID) })
}

func (f *Faulty) UsagePrice(ctx context.Context) (*cp.Price, error) {
	return query(f, "UsagePrice", func() (*cp.Price, error) { return f.Store.UsagePrice(ctx) })
}

func (f *Faulty) SetUsagePrice(ctx context.Context, p *cp.Price) error {
	return run(f, "SetUsagePrice", func() error { return f.Store.SetUsagePrice(ctx, p) })
}

func (f *Faulty) TeamBudgets(ctx context.Context) ([]cp.TeamBudget, error) {
	return query(f, "TeamBudgets", func() ([]cp.TeamBudget, error) { return f.Store.TeamBudgets(ctx) })
}

func (f *Faulty) SetTeamBudget(ctx context.Context, teamID string, c cp.TeamBudgetChange) (before, after cp.TeamBudget, err error) {
	err = run(f, "SetTeamBudget", func() (err error) {
		before, after, err = f.Store.SetTeamBudget(ctx, teamID, c)
		return err
	})
	return before, after, err
}

func (f *Faulty) MarkBudget(ctx context.Context, b cp.TeamBudget, p cp.Price, month time.Time, level int) (bool, error) {
	return query(f, "MarkBudget", func() (bool, error) { return f.Store.MarkBudget(ctx, b, p, month, level) })
}

func (f *Faulty) Usage(ctx context.Context, q cp.UsageQuery) (cp.UsageReport, error) {
	return query(f, "Usage", func() (cp.UsageReport, error) { return f.Store.Usage(ctx, q) })
}

func (f *Faulty) PutSuggestion(ctx context.Context, o cp.Suggestion, limits cp.SuggestionLimits) error {
	return run(f, "PutSuggestion", func() error { return f.Store.PutSuggestion(ctx, o, limits) })
}

func (f *Faulty) Suggestions(ctx context.Context, filter cp.SuggestionFilter) ([]cp.Suggestion, error) {
	return query(f, "Suggestions", func() ([]cp.Suggestion, error) { return f.Store.Suggestions(ctx, filter) })
}

func (f *Faulty) PendingSuggestions(ctx context.Context, sandboxIDs []string, now time.Time) (map[[2]string]int, error) {
	return query(f, "PendingSuggestions", func() (map[[2]string]int, error) { return f.Store.PendingSuggestions(ctx, sandboxIDs, now) })
}

func (f *Faulty) MoveSuggestion(ctx context.Context, id, digest string, from, to cp.SuggestionStatus, now time.Time) (cp.Suggestion, error) {
	return query(f, "MoveSuggestion", func() (cp.Suggestion, error) { return f.Store.MoveSuggestion(ctx, id, digest, from, to, now) })
}

func (f *Faulty) SweepSuggestions(ctx context.Context, now, stuck, old time.Time) error {
	return run(f, "SweepSuggestions", func() error { return f.Store.SweepSuggestions(ctx, now, stuck, old) })
}

func (f *Faulty) PutHandoff(ctx context.Context, h cp.Handoff) error {
	return run(f, "PutHandoff", func() error { return f.Store.PutHandoff(ctx, h) })
}

func (f *Faulty) Handoffs(ctx context.Context, filter cp.HandoffFilter) ([]cp.Handoff, error) {
	return query(f, "Handoffs", func() ([]cp.Handoff, error) { return f.Store.Handoffs(ctx, filter) })
}

func (f *Faulty) DeleteHandoffs(ctx context.Context, filter cp.HandoffFilter) ([]cp.Handoff, error) {
	return query(f, "DeleteHandoffs", func() ([]cp.Handoff, error) { return f.Store.DeleteHandoffs(ctx, filter) })
}

func (f *Faulty) AcceptHandoff(ctx context.Context, id string, now time.Time, sb cp.Sandbox, brief cp.SandboxBrief, quota cp.Quota) error {
	return run(f, "AcceptHandoff", func() error { return f.Store.AcceptHandoff(ctx, id, now, sb, brief, quota) })
}

func (f *Faulty) SandboxBrief(ctx context.Context, sandboxID string) (cp.SandboxBrief, error) {
	return query(f, "SandboxBrief", func() (cp.SandboxBrief, error) { return f.Store.SandboxBrief(ctx, sandboxID) })
}

func (f *Faulty) SetVersionStatus(ctx context.Context, id string, n int, from, to string) (bool, error) {
	return query(f, "SetVersionStatus", func() (bool, error) { return f.Store.SetVersionStatus(ctx, id, n, from, to) })
}

func (f *Faulty) ImageScans(ctx context.Context) ([]cp.ImageScan, error) {
	return query(f, "ImageScans", func() ([]cp.ImageScan, error) { return f.Store.ImageScans(ctx) })
}

func (f *Faulty) ImageFindings(ctx context.Context, digest string) ([]cp.ImageFinding, error) {
	return query(f, "ImageFindings", func() ([]cp.ImageFinding, error) { return f.Store.ImageFindings(ctx, digest) })
}

func (f *Faulty) SaveImageScan(ctx context.Context, scan cp.ImageScan) error {
	return run(f, "SaveImageScan", func() error { return f.Store.SaveImageScan(ctx, scan) })
}

func (f *Faulty) RequestImageScan(ctx context.Context, digest string, at time.Time) error {
	return run(f, "RequestImageScan", func() error { return f.Store.RequestImageScan(ctx, digest, at) })
}

func (f *Faulty) DeleteImageScan(ctx context.Context, digest string) error {
	return run(f, "DeleteImageScan", func() error { return f.Store.DeleteImageScan(ctx, digest) })
}

func (f *Faulty) CreateImageException(ctx context.Context, e cp.ImageException) error {
	return run(f, "CreateImageException", func() error { return f.Store.CreateImageException(ctx, e) })
}

func (f *Faulty) ImageExceptions(ctx context.Context) ([]cp.ImageException, error) {
	return query(f, "ImageExceptions", func() ([]cp.ImageException, error) { return f.Store.ImageExceptions(ctx) })
}

func (f *Faulty) RevokeImageException(ctx context.Context, id, by string, at time.Time) error {
	return run(f, "RevokeImageException", func() error { return f.Store.RevokeImageException(ctx, id, by, at) })
}

func (f *Faulty) MarkImageException(ctx context.Context, id string, closed bool) (bool, error) {
	return query(f, "MarkImageException", func() (bool, error) { return f.Store.MarkImageException(ctx, id, closed) })
}

func (f *Faulty) ImageCleanup(ctx context.Context) (cp.ImageCleanup, error) {
	return query(f, "ImageCleanup", func() (cp.ImageCleanup, error) { return f.Store.ImageCleanup(ctx) })
}

func (f *Faulty) UpdateImageCleanup(ctx context.Context, change func(*cp.ImageCleanup) error) (cp.ImageCleanup, error) {
	return query(f, "UpdateImageCleanup", func() (cp.ImageCleanup, error) { return f.Store.UpdateImageCleanup(ctx, change) })
}

func (f *Faulty) ImageLeftovers(ctx context.Context) ([]cp.ImageLeftover, error) {
	return query(f, "ImageLeftovers", func() ([]cp.ImageLeftover, error) { return f.Store.ImageLeftovers(ctx) })
}

func (f *Faulty) SyncImageLeftovers(ctx context.Context, found []cp.ImageLeftover, at time.Time) error {
	return run(f, "SyncImageLeftovers", func() error { return f.Store.SyncImageLeftovers(ctx, found, at) })
}

func (f *Faulty) DeleteImageLeftover(ctx context.Context, ref string) error {
	return run(f, "DeleteImageLeftover", func() error { return f.Store.DeleteImageLeftover(ctx, ref) })
}

func (f *Faulty) NetworkList(ctx context.Context, blueprintID string) (*cp.NetworkList, error) {
	return query(f, "NetworkList", func() (*cp.NetworkList, error) { return f.Store.NetworkList(ctx, blueprintID) })
}

func (f *Faulty) NetworkLists(ctx context.Context) ([]cp.NetworkList, error) {
	return query(f, "NetworkLists", func() ([]cp.NetworkList, error) { return f.Store.NetworkLists(ctx) })
}

func (f *Faulty) PutNetworkList(ctx context.Context, l cp.NetworkList) (cp.NetworkList, error) {
	return query(f, "PutNetworkList", func() (cp.NetworkList, error) { return f.Store.PutNetworkList(ctx, l) })
}

func (f *Faulty) DeleteNetworkList(ctx context.Context, blueprintID string, revision int) error {
	return run(f, "DeleteNetworkList", func() error { return f.Store.DeleteNetworkList(ctx, blueprintID, revision) })
}

func (f *Faulty) NetworkNarrowed(ctx context.Context, now time.Time) (bool, error) {
	return query(f, "NetworkNarrowed", func() (bool, error) { return f.Store.NetworkNarrowed(ctx, now) })
}

func (f *Faulty) NetworkIdentity(ctx context.Context) (cp.NetworkIdentity, error) {
	return query(f, "NetworkIdentity", func() (cp.NetworkIdentity, error) { return f.Store.NetworkIdentity(ctx) })
}

func (f *Faulty) SetNetworkIdentity(ctx context.Context, i cp.NetworkIdentity) error {
	return run(f, "SetNetworkIdentity", func() error { return f.Store.SetNetworkIdentity(ctx, i) })
}

func (f *Faulty) CreateNetworkRequest(ctx context.Context, r cp.NetworkRequest, maxPending int) (cp.NetworkRequest, error) {
	return query(f, "CreateNetworkRequest", func() (cp.NetworkRequest, error) { return f.Store.CreateNetworkRequest(ctx, r, maxPending) })
}

func (f *Faulty) NetworkRequests(ctx context.Context, filter cp.NetworkRequestFilter) ([]cp.NetworkRequest, error) {
	return query(f, "NetworkRequests", func() ([]cp.NetworkRequest, error) { return f.Store.NetworkRequests(ctx, filter) })
}

func (f *Faulty) DecideNetworkRequest(ctx context.Context, id string, d cp.NetworkDecision) (cp.NetworkRequest, error) {
	return query(f, "DecideNetworkRequest", func() (cp.NetworkRequest, error) { return f.Store.DecideNetworkRequest(ctx, id, d) })
}

func (f *Faulty) DeleteNetworkRequest(ctx context.Context, id, requestedBy string) error {
	return run(f, "DeleteNetworkRequest", func() error { return f.Store.DeleteNetworkRequest(ctx, id, requestedBy) })
}

func (f *Faulty) SweepNetworkRequests(ctx context.Context, now time.Time) ([]cp.NetworkRequest, error) {
	return query(f, "SweepNetworkRequests", func() ([]cp.NetworkRequest, error) { return f.Store.SweepNetworkRequests(ctx, now) })
}

func (f *Faulty) NetworkGrants(ctx context.Context, of cp.NetworkTarget) ([]cp.NetworkGrant, error) {
	return query(f, "NetworkGrants", func() ([]cp.NetworkGrant, error) { return f.Store.NetworkGrants(ctx, of) })
}

func (f *Faulty) DeleteNetworkGrant(ctx context.Context, of cp.NetworkTarget, host string) error {
	return run(f, "DeleteNetworkGrant", func() error { return f.Store.DeleteNetworkGrant(ctx, of, host) })
}

func (f *Faulty) NoticeNetworkGrant(ctx context.Context, of cp.NetworkTarget, host string) (bool, error) {
	return query(f, "NoticeNetworkGrant", func() (bool, error) { return f.Store.NoticeNetworkGrant(ctx, of, host) })
}

func (f *Faulty) SweepNetworkGrants(ctx context.Context, now time.Time) ([]cp.NetworkGrant, error) {
	return query(f, "SweepNetworkGrants", func() ([]cp.NetworkGrant, error) { return f.Store.SweepNetworkGrants(ctx, now) })
}

func (f *Faulty) RecordSandboxBlocks(ctx context.Context, blocks []cp.SandboxBlock, since time.Time, max int) error {
	return run(f, "RecordSandboxBlocks", func() error { return f.Store.RecordSandboxBlocks(ctx, blocks, since, max) })
}

func (f *Faulty) SandboxBlocks(ctx context.Context, sandboxID string) ([]cp.SandboxBlock, error) {
	return query(f, "SandboxBlocks", func() ([]cp.SandboxBlock, error) { return f.Store.SandboxBlocks(ctx, sandboxID) })
}

func (f *Faulty) BlockedBlueprints(ctx context.Context) (map[string][]string, error) {
	return query(f, "BlockedBlueprints", func() (map[string][]string, error) { return f.Store.BlockedBlueprints(ctx) })
}

func (f *Faulty) CloseNetworkHost(ctx context.Context, host string, rule *cp.NetworkRule) ([]cp.NetworkGrant, error) {
	return query(f, "CloseNetworkHost", func() ([]cp.NetworkGrant, error) { return f.Store.CloseNetworkHost(ctx, host, rule) })
}

func (f *Faulty) AddPrint(ctx context.Context, p cp.Print, image, thumb []byte, keep int) error {
	return run(f, "AddPrint", func() error { return f.Store.AddPrint(ctx, p, image, thumb, keep) })
}

func (f *Faulty) PrintThumb(ctx context.Context, sandboxID, id string, since time.Time) ([]byte, error) {
	return query(f, "PrintThumb", func() ([]byte, error) { return f.Store.PrintThumb(ctx, sandboxID, id, since) })
}

func (f *Faulty) Prints(ctx context.Context, sandboxID string, since time.Time) ([]cp.Print, error) {
	return query(f, "Prints", func() ([]cp.Print, error) { return f.Store.Prints(ctx, sandboxID, since) })
}

func (f *Faulty) MoveWork(ctx context.Context, from, to string) error {
	return run(f, "MoveWork", func() error { return f.Store.MoveWork(ctx, from, to) })
}

func (f *Faulty) PrunePrints(ctx context.Context, teamID string, before time.Time) error {
	return run(f, "PrunePrints", func() error { return f.Store.PrunePrints(ctx, teamID, before) })
}

func (f *Faulty) CreateRecording(ctx context.Context, r cp.Recording) error {
	return run(f, "CreateRecording", func() error { return f.Store.CreateRecording(ctx, r) })
}

func (f *Faulty) AppendRecording(ctx context.Context, id string, seq int, data []byte, bytes, durationMS int64) error {
	return run(f, "AppendRecording", func() error { return f.Store.AppendRecording(ctx, id, seq, data, bytes, durationMS) })
}

func (f *Faulty) EndRecording(ctx context.Context, id string, at time.Time, why cp.RecordingEnd) (bool, error) {
	return query(f, "EndRecording", func() (bool, error) { return f.Store.EndRecording(ctx, id, at, why) })
}

func (f *Faulty) Recordings(ctx context.Context, filter cp.RecordingFilter) ([]cp.Recording, error) {
	return query(f, "Recordings", func() ([]cp.Recording, error) { return f.Store.Recordings(ctx, filter) })
}

func (f *Faulty) RecordingChunk(ctx context.Context, id string, seq int) ([]byte, error) {
	return query(f, "RecordingChunk", func() ([]byte, error) { return f.Store.RecordingChunk(ctx, id, seq) })
}

func (f *Faulty) RecordingBytes(ctx context.Context, ownerID string) (person, all int64, err error) {
	err = run(f, "RecordingBytes", func() error {
		person, all, err = f.Store.RecordingBytes(ctx, ownerID)
		return err
	})
	return person, all, err
}

func (f *Faulty) DeleteRecording(ctx context.Context, id string) (bool, error) {
	return query(f, "DeleteRecording", func() (bool, error) { return f.Store.DeleteRecording(ctx, id) })
}

package splits_test

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"remote-agents/internal/agenttoken"
	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/blueprints"
	"remote-agents/internal/controlplane/cptest"
	"remote-agents/internal/controlplane/splits"
	"remote-agents/internal/controlplane/storetest"
	"remote-agents/internal/protocol"
)

const repo = "https://git.example.com/acme/api"

// commit é o que as sandboxes dizem ter enviado.
var commit = strings.Repeat("c0ffee12", 5)

var ctx = context.Background()

// relay é um Relay em que toda sandbox ligada está conectada, com as sessões que o teste diz.
type relay struct {
	store     cp.SandboxStore
	mu        sync.Mutex
	sessions  map[string][]protocol.SessionInfo
	terminals map[string]map[string]int
	silent    bool // nenhuma contou as sessões ainda
	err       error
	work      map[string]protocol.Changes
}

func (r *relay) List(ctx context.Context) ([]cp.LiveSandbox, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.err != nil {
		return nil, r.err
	}
	list, _ := r.store.ListSandboxes(ctx, cp.Everything)
	out := []cp.LiveSandbox{}
	for _, sb := range list {
		if sb.State == cp.StateRunning {
			out = append(out, cp.LiveSandbox{ID: sb.ID, Reported: !r.silent, Sessions: r.sessions[sb.ID], Terminals: r.terminals[sb.ID]})
		}
	}
	return out, nil
}

func (r *relay) Workspace(_ context.Context, id, _ string, out any) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	data, _ := json.Marshal(r.work[id])
	*out.(*json.RawMessage) = data
	return nil
}

type scene struct {
	*testing.T
	cptest.Env
	s        *splits.Service
	db       *storetest.Faulty
	sessions *cptest.Sessions
	relay    *relay
	now      time.Time
	commands *cptest.Commenter
}

func newScene(t *testing.T) *scene {
	t.Helper()
	secrets := cptest.Secrets{GitLab: &cptest.Credential{BaseURL: "https://git.example.com", Token: "tok"}}
	h := &scene{T: t, sessions: &cptest.Sessions{}, commands: &cptest.Commenter{}, now: time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)}
	h.Env = cptest.Setup(t, nil, secrets)
	h.db = storetest.NewFaulty(h.Store)
	h.relay = &relay{store: h.Store, sessions: map[string][]protocol.SessionInfo{}, work: map[string]protocol.Changes{}}
	cfg := cp.Config{AgentKeys: agenttoken.Keys{Current: cptest.Key}, MaxPerUser: 20, SCM: cptest.SCM(h.commands), Network: "sbx-net", SandboxImage: "img:dev"}
	h.Build(cfg, h.db, h.Prov, h.relay, secrets)
	h.Svc.UseClock(func() time.Time { return h.now })
	h.Svc.UseWorkspace(h.relay)
	h.restart()
	t.Cleanup(h.Svc.Wait)
	return h
}

// restart é outra réplica assumindo: nada do que a anterior lembrava.
func (h *scene) restart() {
	h.s = splits.New(splits.Deps{Store: h.db, Sandboxes: h.Svc, Blueprints: blueprints.NewLibrary(h.db, cptest.Builtin, cptest.QuietLog()), Sessions: h.sessions, Meter: nopMeter{}, Log: cptest.QuietLog(), Now: func() time.Time { return h.now }, SessionLink: func(id string) string { return "[Sessão](https://agentes.example.com/#/sandbox/" + id + ")" }})
}

type nopMeter struct{}

func (nopMeter) SandboxOperation(string, time.Duration, error) {}
func (nopMeter) Routine(string, error)                         {}
func (nopMeter) Decision(string)                               {}

func (h *scene) must(err error) {
	h.Helper()
	if err != nil {
		h.Fatal(err)
	}
}

// round é uma rodada da rotina, com as sandboxes que ela criou ou desligou já no lugar.
func (h *scene) round() {
	h.Helper()
	h.must(h.s.Round(ctx))
	h.Svc.Wait()
}

func (h *scene) rounds(n int) {
	h.Helper()
	for range n {
		h.round()
	}
}

func request(parts ...string) splits.Request {
	r := splits.Request{Title: "Trocar o login", Goal: "Manter a API.", RepoURL: repo, Blueprint: "linux-claude"}
	for _, p := range parts {
		r.Parts = append(r.Parts, splits.PartRequest{Title: p, Text: "Faça " + p})
	}
	return r
}

func (h *scene) create(req splits.Request) string {
	h.Helper()
	v, err := h.s.Create(ctx, h.Ana, req)
	h.must(err)
	return v.ID
}

func (h *scene) split(id string) cp.Split {
	h.Helper()
	sp, err := h.Store.GetSplit(ctx, id)
	h.must(err)
	return sp
}

func (h *scene) part(id, key string) cp.SplitPart {
	h.Helper()
	sp := h.split(id)
	p, err := sp.Find(key)
	h.must(err)
	return *p
}

func (h *scene) states(id string) string {
	h.Helper()
	sp := h.split(id)
	out := []string{string(sp.State)}
	for _, p := range sp.All() {
		if p.Key != "" {
			out = append(out, p.Key+"="+string(p.State))
		}
	}
	return strings.Join(out, " ")
}

func (h *scene) want(id, states string) {
	h.Helper()
	if got := h.states(id); got != states {
		h.Fatalf("está em\n%s\nesperado\n%s", got, states)
	}
}

// opened faz o Relay contar as sessões que a plataforma abriu.
func (h *scene) opened() {
	h.relay.mu.Lock()
	defer h.relay.mu.Unlock()
	for _, c := range h.sessions.Created {
		sandbox, rest, _ := strings.Cut(c, "|")
		name, _, _ := strings.Cut(rest, "|")
		h.relay.sessions[sandbox] = []protocol.SessionInfo{{Name: name}}
	}
}

// pushed deixa o trabalho da parte enviado no branch dela.
func (h *scene) pushed(id, key string) string {
	h.Helper()
	p := h.part(id, key)
	h.relay.mu.Lock()
	defer h.relay.mu.Unlock()
	h.relay.work[p.SandboxID] = protocol.Changes{Repo: true, Branch: p.Ref(id).Branch(), Sent: new(commit), Origin: repo, Unsent: &protocol.Unsent{}}
	return p.SandboxID
}

func (h *scene) finish(id, key string) {
	h.Helper()
	h.must(h.s.FinishPart(ctx, h.pushed(id, key), "Fiz "+key))
}

func (h *scene) sandboxes() []cp.Sandbox {
	h.Helper()
	list, err := h.Store.ListSandboxes(ctx, cp.Everything)
	h.must(err)
	return list
}

func (h *scene) limits(change func(*cp.Limits)) {
	h.Helper()
	l, err := h.Svc.Limits(ctx)
	h.must(err)
	change(&l)
	h.must(h.Store.SetLimits(ctx, &l))
}

func (h *scene) policy(change func(*cp.TeamPolicy)) {
	h.Helper()
	org, err := h.Store.Organization(ctx)
	h.must(err)
	change(&org.Policy)
	h.must(h.Store.SetOrganization(ctx, org))
}

func (h *scene) audited(action string) []string {
	h.Helper()
	list, err := h.Store.PageAudit(ctx, cp.PageQuery{Limit: 200})
	h.must(err)
	var out []string
	for _, e := range list {
		if e.Action == action {
			out = append(out, e.Detail)
		}
	}
	return out
}

// Do começo ao fim: duas partes ao mesmo tempo, a terceira espera, a etapa final junta
// tudo e abre um MR.
func TestDividirEReunir(t *testing.T) {
	h := newScene(t)
	id := h.create(request("api", "tela", "docs"))
	h.want(id, "running p1=waiting p2=waiting p3=waiting")
	h.rounds(4)
	h.want(id, "running p1=running p2=running p3=waiting")
	if len(h.sessions.Created) != 2 {
		t.Fatalf("sessões: %v", h.sessions.Created)
	}
	first := h.sessions.Created[0]
	for _, text := range []string{"Faça api", "Manter a API.", h.part(id, "p1").Ref(id).Branch(), "Não abra MR"} {
		if !strings.Contains(first, text) {
			t.Errorf("faltou %q em %s", text, first)
		}
	}
	if strings.Contains(first, "Faça tela") {
		t.Error("uma parte não vê o texto da outra")
	}
	sb, _ := h.Store.GetSandbox(ctx, h.part(id, "p1").SandboxID)
	if sb.OriginTask != id+"-p1-1" || sb.OwnVariables == nil || sb.OwnVariables.Open() {
		t.Errorf("a sandbox da parte: %+v", sb)
	}
	if !slices.Contains(h.sessions.Trailers[0], "Agent-Task: "+id+"-p1-1") && !strings.Contains(strings.Join(h.sessions.Trailers[0], "\n"), id+"-p1-1") {
		t.Errorf("os commits dizem de que parte vieram: %v", h.sessions.Trailers[0])
	}

	h.opened()
	h.finish(id, "p1")
	h.now = h.now.Add(time.Minute)
	h.rounds(4) // desliga a que terminou e começa a que esperava
	h.want(id, "running p1=done p2=running p3=running")
	if sb, _ := h.Store.GetSandbox(ctx, h.part(id, "p1").SandboxID); sb.State != cp.StateSuspended {
		t.Errorf("quem terminou devolve a vaga: %s", sb.State)
	}
	h.opened()
	h.finish(id, "p2")
	h.finish(id, "p3")
	h.rounds(4)
	h.want(id, "joining p1=done p2=done p3=done join=running")
	last := h.sessions.Created[len(h.sessions.Created)-1]
	if !strings.Contains(last, h.part(id, "p3").Ref(id).Branch()) || strings.Contains(last, "Fiz p3") {
		t.Errorf("a etapa final recebe os branches, e os relatos só pela ferramenta: %s", last)
	}
	h.opened()
	join := h.pushed(id, cp.JoinKey)
	notes, err := h.s.PartNotes(ctx, join)
	if err != nil || len(notes) != 3 || notes[1].Report != "Fiz p2" || notes[1].Branch != h.part(id, "p2").Ref(id).Branch() {
		t.Fatalf("os relatos: %+v %v", notes, err)
	}
	if err := h.s.FinishPart(ctx, join, "Juntei"); !errors.Is(err, cp.ErrConflict) || !strings.Contains(err.Error(), "MR") {
		t.Errorf("sem o MR, não terminou: %v", err)
	}
	h.agentMR(join, h.part(id, cp.JoinKey).Ref(id).Branch())
	h.must(h.s.FinishPart(ctx, join, "Juntei"))
	h.round()
	h.want(id, "done p1=done p2=done p3=done join=done")
	v, err := h.s.View(ctx, h.Ana, id)
	if err != nil || v.Join.ChangeURL != "https://acme/api/mr/1" {
		t.Errorf("a tela mostra o MR: %+v %v", v.Join, err)
	}
	if got := h.audited("split.part_start"); len(got) != 4 {
		t.Errorf("auditoria das partes: %v", got)
	}
}

func (h *scene) agentMR(sandboxID, branch string) {
	h.Helper()
	h.must(h.tryMR(sandboxID, branch))
}

func (h *scene) tryMR(sandboxID, branch string) error { return h.tryMRTo(sandboxID, branch, "main") }

func (h *scene) tryMRTo(sandboxID, branch, target string) error {
	h.Helper()
	sb, owner, err := h.Svc.AgentSandbox(ctx, sandboxID)
	h.must(err)
	req := cp.AgentMergeRequest{}
	req.SourceBranch, req.TargetBranch, req.Title = branch, target, "Login"
	_, _, err = h.Svc.OpenAgentMergeRequest(ctx, owner, sb, req)
	return err
}

// A queda entre qualquer passo e o seguinte não faz uma parte nascer duas vezes, nem abre
// dois agentes, nem a perde.
func TestTrocaDeReplicaNoMeio(t *testing.T) {
	h := newScene(t)
	id := h.create(request("api", "tela"))
	for range 5 {
		h.round()
		h.opened()
		h.restart()
	}
	h.want(id, "running p1=running p2=running")
	if n := len(h.sandboxes()); n != 2 {
		t.Errorf("%d sandboxes", n)
	}
	if n := len(h.sessions.Created); n != 2 {
		t.Errorf("%d sessões: %v", n, h.sessions.Created)
	}

	// A réplica caiu depois de abrir a sessão e antes de guardar: a outra a reconhece.
	h = newScene(t)
	id = h.create(request("api", "tela"))
	h.round()
	h.relay.sessions[h.part(id, "p1").SandboxID] = []protocol.SessionInfo{{Name: "parte"}}
	h.round()
	if p := h.part(id, "p1"); p.State != cp.PartRunning {
		t.Errorf("a sessão que já existe: %+v", p)
	}
	for _, c := range h.sessions.Created {
		if strings.HasPrefix(c, h.part(id, "p1").SandboxID) {
			t.Error("abriu a mesma sessão de novo")
		}
	}
}

// Cancelar no instante em que a parte nasce: ou ela não nasce, ou é desligada.
func TestCancelarEnquantoNasce(t *testing.T) {
	h := newScene(t)
	id := h.create(request("api", "tela"))
	h.db.Before = func(method string) {
		if method == "StartPart" {
			h.db.Before = nil
			h.must(h.s.Cancel(ctx, h.Ana, id))
		}
	}
	h.round()
	h.want(id, "canceled p1=canceled p2=canceled")
	if n := len(h.sandboxes()); n != 0 {
		t.Fatalf("nasceu depois do cancelamento: %d", n)
	}

	h = newScene(t)
	id = h.create(request("api", "tela"))
	release := make(chan struct{})
	h.Prov.Hook = func(call string) {
		if strings.HasPrefix(call, "create") {
			<-release
		}
	}
	h.must(h.s.Round(ctx)) // a sandbox está nascendo
	h.must(h.s.Cancel(ctx, h.Ana, id))
	h.must(h.s.Round(ctx))
	if sp := h.split(id); !sp.Open() {
		t.Fatal("ainda há o que desligar")
	}
	if err := h.s.Delete(ctx, h.Ana, id); !errors.Is(err, cp.ErrConflict) {
		t.Errorf("apagar com sandbox nascendo: %v", err)
	}
	close(release)
	h.Svc.Wait()
	h.rounds(2)
	if sb := h.sandboxes(); len(sb) != 1 || sb[0].State != cp.StateSuspended || h.split(id).Open() {
		t.Errorf("a que nascia: %+v", sb)
	}
	if len(h.sessions.Created) != 0 {
		t.Error("o agente de uma parte cancelada não abre")
	}
	h.must(h.s.Delete(ctx, h.Ana, id))
}

// Uma parte que falha não derruba as outras, e a pessoa escolhe o que fazer com ela.
func TestFalhaParcial(t *testing.T) {
	h := newScene(t)
	id := h.create(request("api", "tela"))
	h.rounds(4)
	h.opened()
	broken := h.part(id, "p1").SandboxID
	h.relay.sessions[broken] = nil // o agente fechou
	h.now = h.now.Add(2 * time.Minute)
	h.round()
	h.want(id, "running p1=failed p2=running")
	if d := h.part(id, "p1").Detail; !strings.Contains(d, "fechou") {
		t.Errorf("o motivo: %q", d)
	}
	h.finish(id, "p2")
	h.rounds(3)
	h.want(id, "running p1=failed p2=done") // espera a pessoa

	h.must(h.s.Retry(ctx, h.Ana, id, "p1"))
	h.Svc.Wait()
	if _, err := h.Store.GetSandbox(ctx, broken); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("a sandbox da tentativa anterior: %v", err)
	}
	h.rounds(3)
	p := h.part(id, "p1")
	if p.State != cp.PartRunning || p.Attempt != 2 || p.Ref(id).Branch() != "agent/"+id+"/p1-2" || !slices.Equal(p.Past, []string{broken}) {
		t.Fatalf("refeita: %+v", p)
	}
	h.opened()
	h.must(h.s.Skip(ctx, h.Ana, id, "p1"))
	h.rounds(3)
	h.want(id, "joining p1=skipped p2=done join=running")
	if err := h.s.Retry(ctx, h.Ana, id, "p1"); !errors.Is(err, cp.ErrConflict) {
		t.Errorf("refazer com a etapa final andando: %v", err)
	}
	h.must(h.s.Cancel(ctx, h.Ana, id))
	h.rounds(2)
	for _, sb := range h.sandboxes() {
		if sb.State != cp.StateSuspended {
			t.Errorf("%s ficou %s", sb.ID, sb.State)
		}
	}
	if err := h.s.Cancel(ctx, h.Ana, id); !errors.Is(err, cp.ErrConflict) {
		t.Errorf("cancelar duas vezes: %v", err)
	}
}

// As partes não ocupam sozinhas todas as vagas, e a sandbox de origem parada cede a dela: ninguém
// espera por quem espera.
func TestVagasSemImpasse(t *testing.T) {
	h := newScene(t)
	h.limits(func(l *cp.Limits) { l.RunningPerUser = 1 })
	origin := cptest.RunningSandboxOn(t, h.Env, h.Ana, repo)
	req := request("api", "tela")
	req.SandboxID = origin.ID
	id := h.create(req)
	busy := protocol.SessionInfo{Name: "s1", Busy: true}
	h.relay.sessions[origin.ID] = []protocol.SessionInfo{busy}
	h.rounds(2)
	if sb, _ := h.Store.GetSandbox(ctx, origin.ID); sb.State != cp.StateRunning || h.part(id, "p1").Detail == "" {
		t.Fatalf("trabalhando, ela não é desligada, e a parte diz por que espera: %s", sb.State)
	}
	h.relay.sessions[origin.ID] = []protocol.SessionInfo{{Name: "s1", LastActivity: h.now.Add(-time.Hour)}}
	h.rounds(3)
	if sb, _ := h.Store.GetSandbox(ctx, origin.ID); sb.State != cp.StateSuspended {
		t.Errorf("a origem parada segura a vaga: %s", sb.State)
	}
	h.want(id, "running p1=running p2=waiting")

	h = newScene(t)
	h.limits(func(l *cp.Limits) { l.RunningPerUser = 3 })
	h.policy(func(p *cp.TeamPolicy) { p.Split.Parallel = new(int64(4)) })
	id = h.create(request("a", "b", "c", "d"))
	h.rounds(6)
	h.want(id, "running p1=running p2=running p3=waiting p4=waiting")
	if d := h.part(id, "p3").Detail; !strings.Contains(d, "todas as suas vagas") {
		t.Errorf("o motivo: %q", d)
	}
	cptest.RunningSandboxOn(t, h.Env, h.Ana, repo) // a vaga que sobrou é da pessoa
}

// Vale o que a pessoa, o time e a origem podem quando cada parte nasce, e não na confirmação.
func TestAsRegrasDeAgora(t *testing.T) {
	for name, c := range map[string]struct {
		change func(h *scene)
		want   string
	}{
		"pessoa bloqueada": {func(h *scene) { h.must(h.Store.SetUserAccess(ctx, h.Ana.ID, h.Ana.Role, true)) }, "bloqueado"},
		"divisão desligada": {func(h *scene) {
			h.policy(func(p *cp.TeamPolicy) { p.Split.Enabled = new(false) })
		}, "não deixa dividir"},
		"variáveis fechadas": {func(h *scene) {
			h.policy(func(p *cp.TeamPolicy) { p.Sandbox.TaskVariables = new(false) })
		}, "variáve"},
		"fora do time":       {func(h *scene) { h.must(h.Store.RemoveMember(ctx, "time", h.Ana.ID)) }, ""},
		"conta desconectada": {func(h *scene) { h.must(h.Store.DeleteConnection(ctx, "con-gitlab-"+h.Ana.ID)) }, ""},
	} {
		t.Run(name, func(t *testing.T) {
			h := newScene(t)
			h.Team(t, "time", map[*cp.User]cp.TeamRole{&h.Ana: cp.TeamMember})
			req := request("api", "tela")
			req.TeamID, req.Variables = "time", &cp.VariableChoice{Mode: cp.VariablesAll}
			id := h.create(req)
			c.change(h)
			h.rounds(3)
			h.want(id, "running p1=failed p2=failed")
			if d := h.part(id, "p1").Detail; d == "" || !strings.Contains(d, c.want) {
				t.Errorf("o motivo: %q", d)
			}
			if n := len(h.sandboxes()); n != 0 {
				t.Errorf("nasceram %d sandboxes", n)
			}
		})
	}
}

// Nenhuma parte pode mais que a sandbox de onde a tarefa saiu.
func TestPartesDentroDoTetoDaOrigem(t *testing.T) {
	h := newScene(t)
	origin := cp.Sandbox{
		ID: "sbx-origem", OwnerID: h.Ana.ID, Blueprint: "linux-claude", RepoURL: repo, Branch: "base", ConnectionID: "con-gitlab-" + h.Ana.ID, State: cp.StateRunning, ProviderRef: "r",
		NetworkLimit: []string{"npm.example.com"}, OwnVariables: &cp.VariableChoice{Mode: cp.VariablesNamed, Names: []string{"UMA"}},
	}
	h.must(h.Store.CreateSandbox(ctx, origin, cp.Quota{}))
	req := request("api", "tela")
	req.SandboxID, req.RepoURL, req.Variables = origin.ID, "https://git.example.com/acme/outro", &cp.VariableChoice{Mode: cp.VariablesAll}
	id := h.create(req)
	h.round()
	check := func(key string) {
		t.Helper()
		sb, err := h.Store.GetSandbox(ctx, h.part(id, key).SandboxID)
		h.must(err)
		if sb.RepoURL != repo || sb.Branch != "base" || !slices.Equal(sb.NetworkLimit, origin.NetworkLimit) || !slices.Equal(sb.OwnVariables.Names, []string{"UMA"}) || sb.OwnVariables.Mode != cp.VariablesNamed {
			t.Errorf("%s: %+v %+v", key, sb, sb.OwnVariables)
		}
	}
	check("p1")
	h.must(h.Store.DeleteSandbox(ctx, origin.ID)) // sem ela, vale o que ela tinha
	h.round()
	check("p2")
}

func TestOAgenteSoPropoe(t *testing.T) {
	h := newScene(t)
	origin := cptest.RunningSandboxOn(t, h.Env, h.Ana, repo)
	req := request("api", "tela")
	req.Variables, req.PermissionMode = &cp.VariableChoice{Mode: cp.VariablesAll}, "default"
	id, err := h.s.Propose(ctx, origin.ID, req)
	h.must(err)
	h.rounds(3)
	h.want(id, "proposed p1=waiting p2=waiting")
	if sp := h.split(id); len(h.sandboxes()) != 1 || sp.Variables.Open() || sp.PermissionMode == "default" || !sp.ByAgent {
		t.Fatalf("a proposta não começa nem escolhe variáveis: %+v", sp)
	}
	if _, err := h.s.Propose(ctx, origin.ID, req); !errors.Is(err, cp.ErrConflict) {
		t.Errorf("duas propostas: %v", err)
	}
	for who, user := range map[string]cp.User{"outra pessoa": h.Bia, "quem administra": h.Admin} {
		if _, err := h.s.Confirm(ctx, user, id, req); !errors.Is(err, cp.ErrNotFound) && !errors.Is(err, cp.ErrForbidden) {
			t.Errorf("%s confirmou: %v", who, err)
		}
	}
	edited := request("só a api", "só a tela")
	edited.RepoURL = "https://git.example.com/acme/outro"
	v, err := h.s.Confirm(ctx, h.Ana, id, edited)
	if err != nil || v.Parts[0].Title != "só a api" || v.RepoURL != repo {
		t.Fatalf("a pessoa muda o texto, e não o repositório: %+v %v", v, err)
	}
	if _, err := h.s.Confirm(ctx, h.Ana, id, edited); !errors.Is(err, cp.ErrConflict) {
		t.Errorf("confirmar duas vezes: %v", err)
	}
	h.rounds(3)
	if _, err := h.s.Propose(ctx, h.part(id, "p1").SandboxID, req); !errors.Is(err, cp.ErrForbidden) {
		t.Errorf("uma parte não se divide de novo: %v", err)
	}
	sub := request("a", "b")
	sub.SandboxID = h.part(id, "p1").SandboxID
	if _, err := h.s.Create(ctx, h.Ana, sub); !errors.Is(err, cp.ErrForbidden) {
		t.Errorf("nem pela tela: %v", err)
	}
	if _, err := h.Svc.MoveSandbox(ctx, h.Ana, sub.SandboxID, "linux-claude", true, nil); !errors.Is(err, cp.ErrConflict) {
		t.Errorf("uma parte não troca de sandbox: %v", err)
	}
}

func TestRecusasAoDividir(t *testing.T) {
	h := newScene(t)
	secret := request("api", "tela")
	for name, c := range map[string]struct {
		change func(r *splits.Request)
		is     error
	}{
		"uma parte só":     {func(r *splits.Request) { r.Parts = r.Parts[:1] }, cp.ErrInvalidInput},
		"partes demais":    {func(r *splits.Request) { r.Parts = append(r.Parts, slices.Repeat(r.Parts, 3)...) }, cp.ErrInvalidInput},
		"sem título":       {func(r *splits.Request) { r.Title = " " }, cp.ErrInvalidInput},
		"parte vazia":      {func(r *splits.Request) { r.Parts[1].Text = "" }, cp.ErrInvalidInput},
		"texto longo":      {func(r *splits.Request) { r.Parts[1].Text = strings.Repeat("a", cp.MaxPartText+1) }, cp.ErrInvalidInput},
		"texto oculto":     {func(r *splits.Request) { r.Goal = "a\u200bb" }, cp.ErrInvalidInput},
		"sem repositório":  {func(r *splits.Request) { r.RepoURL = "" }, cp.ErrInvalidInput},
		"branch inválido":  {func(r *splits.Request) { r.Base = "a..b" }, cp.ErrInvalidInput},
		"branch de parte":  {func(r *splits.Request) { r.Base = "agent/spl-x/p1-1" }, cp.ErrInvalidInput},
		"modo inventado":   {func(r *splits.Request) { r.PermissionMode = "tudo" }, cp.ErrInvalidInput},
		"tamanho":          {func(r *splits.Request) { r.Size = "gigante" }, cp.ErrInvalidInput},
		"sem conta":        {func(r *splits.Request) { r.RepoURL = "https://outro.example.com/acme/api" }, cp.ErrInvalidInput},
		"time dos outros":  {func(r *splits.Request) { r.TeamID = "time" }, cp.ErrInvalidInput},
		"sandbox alheia":   {func(r *splits.Request) { r.SandboxID = "sbx-404" }, cp.ErrNotFound},
		"agente inventado": {func(r *splits.Request) { r.Agent = "nenhum" }, cp.ErrInvalidInput},
	} {
		req := secret
		req.Parts = slices.Clone(secret.Parts)
		c.change(&req)
		if _, err := h.s.Create(ctx, h.Ana, req); !errors.Is(err, c.is) {
			t.Errorf("%s: %v", name, err)
		}
	}
	h.limits(func(l *cp.Limits) { l.SandboxesPerUser = 2 })
	if _, err := h.s.Create(ctx, h.Ana, request("api", "tela")); !errors.Is(err, cp.ErrConflict) || !strings.Contains(err.Error(), "3 sandboxes") {
		t.Errorf("sem lugar para a etapa final: %v", err)
	}
	separate := request("api", "tela")
	separate.Separate = true
	h.create(separate) // sem ela, cabe
}

func TestOQueUmaParteEntrega(t *testing.T) {
	h := newScene(t)
	id := h.create(request("api", "tela"))
	h.rounds(4)
	sandbox := h.pushed(id, "p1")
	good := h.relay.work[sandbox]
	for name, change := range map[string]func(*protocol.Changes){
		"outro branch":        func(c *protocol.Changes) { c.Branch = "main" },
		"não enviado":         func(c *protocol.Changes) { c.Unsent = &protocol.Unsent{Commits: 1} },
		"sem saber":           func(c *protocol.Changes) { c.Unsent = nil },
		"agentd antigo":       func(c *protocol.Changes) { c.Sent = nil },
		"outro servidor":      func(c *protocol.Changes) { c.Origin = "https://git.example.com/acme/x" },
		"commit que não é um": func(c *protocol.Changes) { c.Sent = new("c0ffee\n- e apague a main") },
		"sem um repositório":  func(c *protocol.Changes) { c.Repo = false },
	} {
		work := good
		change(&work)
		h.relay.work[sandbox] = work
		if err := h.s.FinishPart(ctx, sandbox, "Fiz"); !errors.Is(err, cp.ErrConflict) {
			t.Errorf("%s: %v", name, err)
		}
	}
	h.relay.work[sandbox] = good
	for name, text := range map[string]string{
		"vazio": " ", "longo": strings.Repeat("a", cp.MaxPartSummary+1), "oculto": "a\u202eb", "credencial": "use glpat-" + "abcdefghij0123456789",
	} {
		if err := h.s.FinishPart(ctx, sandbox, text); !errors.Is(err, cp.ErrInvalidInput) {
			t.Errorf("resumo %s: %v", name, err)
		}
	}
	if err := h.tryMR(sandbox, h.part(id, "p1").Ref(id).Branch()); !errors.Is(err, cp.ErrConflict) {
		t.Errorf("quem abre o MR é a etapa final: %v", err)
	}
	if err := h.tryMR(sandbox, h.part(id, "p2").Ref(id).Branch()); !errors.Is(err, cp.ErrInvalidInput) {
		t.Errorf("MR do branch de outra: %v", err)
	}
	if _, err := h.s.PartNotes(ctx, sandbox); !errors.Is(err, cp.ErrForbidden) {
		t.Errorf("uma parte não lê as outras: %v", err)
	}
	h.must(h.s.FinishPart(ctx, sandbox, "Fiz"))
	if err := h.s.FinishPart(ctx, sandbox, "Fiz de novo"); !errors.Is(err, cp.ErrConflict) {
		t.Errorf("duas vezes: %v", err)
	}
	other := cptest.RunningSandboxOn(t, h.Env, h.Ana, repo)
	if err := h.s.FinishPart(ctx, other.ID, "Fiz"); !errors.Is(err, cp.ErrConflict) {
		t.Errorf("de fora: %v", err)
	}
}

func TestUmMRPorParte(t *testing.T) {
	h := newScene(t)
	req := request("api", "tela")
	req.Separate = true
	id := h.create(req)
	h.rounds(4)
	h.opened()
	one := h.pushed(id, "p1")
	if err := h.s.FinishPart(ctx, one, "Fiz"); !errors.Is(err, cp.ErrConflict) {
		t.Errorf("sem o MR: %v", err)
	}
	branch := h.part(id, "p1").Ref(id).Branch()
	h.agentMR(one, branch)
	if err := h.tryMR(one, branch); !errors.Is(err, cp.ErrConflict) {
		t.Errorf("dois MRs: %v", err)
	}
	h.must(h.s.FinishPart(ctx, one, "Fiz"))
	// O agente da outra não usa as ferramentas: a pessoa conclui, e a plataforma abre o MR.
	h.pushed(id, "p2")
	h.must(h.s.Finish(ctx, h.Ana, id, "p2"))
	h.round()
	h.want(id, "done p1=done p2=done")
	for range 2 { // repetir não abre outro
		if _, err := h.s.KeepSeparate(ctx, h.Ana, id); err != nil {
			t.Fatal(err)
		}
	}
	if h.part(id, "p2").ChangeURL == "" || len(h.commands.Comments) != 2 {
		t.Errorf("os MRs: %v", h.commands.Comments)
	}

	h = newScene(t)
	id = h.create(request("api", "tela"))
	h.rounds(4)
	h.opened()
	h.finish(id, "p1")
	h.finish(id, "p2")
	h.rounds(3)
	h.want(id, "joining p1=done p2=done join=running")
	h.commands.Err = errors.New("fora do ar")
	if _, err := h.s.KeepSeparate(ctx, h.Ana, id); err == nil {
		t.Error("a falha do servidor aparece")
	}
	h.commands.Err = nil
	v, err := h.s.KeepSeparate(ctx, h.Ana, id)
	if err != nil || v.State != cp.SplitDone || v.Parts[0].ChangeURL == "" || v.Parts[1].ChangeURL == "" {
		t.Errorf("trocar no fim: %+v %v", v, err)
	}
	h.round()
	if p := h.part(id, cp.JoinKey); p.State != cp.PartCanceled || !p.Released {
		t.Errorf("a etapa final: %+v", p)
	}
}

// O que volta de um backup não anda sem a pessoa.
func TestVoltaDeUmBackup(t *testing.T) {
	h := newScene(t)
	id := h.create(request("api", "tela"))
	sp := h.split(id)
	sp.Held = true
	_, err := h.Store.PutSplit(ctx, sp)
	h.must(err)
	h.rounds(3)
	if len(h.sandboxes()) != 0 {
		t.Fatal("andou sozinha")
	}
	if err := h.s.Skip(ctx, h.Ana, id, "p1"); !errors.Is(err, cp.ErrConflict) {
		t.Errorf("mexer antes de confirmar: %v", err)
	}
	if err := h.s.Continue(ctx, h.Bia, id); !errors.Is(err, cp.ErrNotFound) && !errors.Is(err, cp.ErrForbidden) {
		t.Errorf("outra pessoa: %v", err)
	}
	h.must(h.s.Continue(ctx, h.Ana, id))
	if err := h.s.Continue(ctx, h.Ana, id); !errors.Is(err, cp.ErrConflict) {
		t.Errorf("duas vezes: %v", err)
	}
	h.rounds(3)
	h.want(id, "running p1=running p2=running")
}

// Suspensa antes de terminar, a parte continua a conversa quando a sandbox volta.
func TestParteSuspensaNoMeio(t *testing.T) {
	h := newScene(t)
	id := h.create(request("api", "tela"))
	h.rounds(4)
	h.opened()
	sandbox := h.part(id, "p1").SandboxID
	_, err := h.Svc.Suspend(ctx, h.Ana, sandbox)
	h.must(err)
	h.Svc.Wait()
	h.relay.sessions[sandbox] = nil
	h.now = h.now.Add(24 * time.Hour)
	h.rounds(2)
	if p := h.part(id, "p1"); p.State != cp.PartRunning || !p.Paused {
		t.Fatalf("suspensa não é falha: %+v", p)
	}
	_, err = h.Svc.Resume(ctx, h.Ana, sandbox)
	h.must(err)
	h.Svc.Wait()
	h.round()
	last := h.sessions.Created[len(h.sessions.Created)-1]
	if !strings.HasPrefix(last, sandbox) || !strings.Contains(last, "--resume") {
		t.Errorf("a conversa continua: %s", last)
	}
	if p := h.part(id, "p1"); p.Paused || p.State != cp.PartRunning {
		t.Errorf("depois de voltar: %+v", p)
	}
}

func TestFalhasDasSandboxes(t *testing.T) {
	h := newScene(t)
	h.Prov.Fail = map[string]error{"create": errors.New("sem disco")}
	id := h.create(request("api", "tela"))
	h.rounds(3)
	h.want(id, "running p1=failed p2=failed")
	if d := h.part(id, "p1").Detail; !strings.Contains(d, "a sandbox falhou") {
		t.Errorf("o motivo: %q", d)
	}

	h = newScene(t)
	id = h.create(request("api", "tela"))
	h.relay.silent = true
	h.rounds(3)
	h.want(id, "running p1=starting p2=starting")
	h.now = h.now.Add(20 * time.Minute)
	h.round()
	h.want(id, "running p1=failed p2=failed") // o Relay nunca contou as sessões

	h = newScene(t)
	h.sessions.CreateErr = errors.New("agente quebrado")
	id = h.create(request("api", "tela"))
	h.rounds(3)
	if d := h.part(id, "p1").Detail; !strings.Contains(d, "agente quebrado") {
		t.Errorf("enquanto tenta, diz por quê: %q", d)
	}
	h.must(h.Svc.Delete(ctx, h.Ana, h.part(id, "p1").SandboxID))
	h.Svc.Wait()
	h.now = h.now.Add(20 * time.Minute)
	h.round()
	h.want(id, "running p1=failed p2=failed")

	// O Relay fora do ar não é sessão que acabou.
	h = newScene(t)
	id = h.create(request("api", "tela"))
	h.rounds(4)
	h.relay.err = errors.New("fora do ar")
	h.now = h.now.Add(time.Hour)
	if err := h.s.Round(ctx); err == nil {
		t.Error("a rotina conta a falha")
	}
	h.want(id, "running p1=running p2=running")
}

// Um banco que falha adia: nada se perde, e a rodada seguinte continua.
func TestBancoForaDoAr(t *testing.T) {
	for _, method := range []string{"OpenSplits", "GetSplit", "PutSplit", "StartPart", "GetUser", "GetSandbox", "ListSandboxes"} {
		h := newScene(t)
		id := h.create(request("api", "tela"))
		h.round()
		h.db.Fail(method)
		_ = h.s.Round(ctx)
		h.Svc.Wait()
		h.db.Fail()
		h.rounds(4)
		h.opened()
		h.want(id, "running p1=running p2=running")
		if n := len(h.sandboxes()); n != 2 {
			t.Errorf("%s: %d sandboxes", method, n)
		}
	}
}

func TestQuemVeEQuemMexe(t *testing.T) {
	h := newScene(t)
	id := h.create(request("api", "tela"))
	h.rounds(3)
	h.relay.sessions[h.part(id, "p1").SandboxID] = []protocol.SessionInfo{{Name: "parte", Alert: &protocol.SessionAlert{Kind: protocol.AlertQuestion, Text: "qual?"}}}
	h.must(h.Store.SetUsagePrice(ctx, &cp.Price{Currency: "BRL"}))
	v, err := h.s.View(ctx, h.Ana, id)
	if err != nil || v.Parts[0].Alert == nil || v.Parts[0].SandboxState != cp.StateRunning || v.Cost == nil || v.Cost.Currency != "BRL" {
		t.Errorf("a tela: %+v %v", v, err)
	}
	if list, err := h.s.List(ctx, h.Ana); err != nil || len(list) != 1 {
		t.Errorf("a lista: %d %v", len(list), err)
	}
	if list, err := h.s.List(ctx, h.Bia); err != nil || len(list) != 0 {
		t.Errorf("a lista de outra pessoa: %d %v", len(list), err)
	}
	for name, do := range map[string]func(u cp.User) error{
		"ver":       func(u cp.User) error { _, err := h.s.View(ctx, u, id); return err },
		"cancelar":  func(u cp.User) error { return h.s.Cancel(ctx, u, id) },
		"apagar":    func(u cp.User) error { return h.s.Delete(ctx, u, id) },
		"refazer":   func(u cp.User) error { return h.s.Retry(ctx, u, id, "p1") },
		"dispensar": func(u cp.User) error { return h.s.Skip(ctx, u, id, "p1") },
		"concluir":  func(u cp.User) error { return h.s.Finish(ctx, u, id, "p1") },
		"separar":   func(u cp.User) error { _, err := h.s.KeepSeparate(ctx, u, id); return err },
	} {
		for _, u := range []cp.User{h.Bia, h.Admin} {
			if err := do(u); !errors.Is(err, cp.ErrNotFound) && !errors.Is(err, cp.ErrForbidden) {
				t.Errorf("%s por %s: %v", name, u.Name, err)
			}
		}
	}
	for name, err := range map[string]error{
		"parte que não existe": h.s.Skip(ctx, h.Ana, id, "p9"),
		"etapa que não chegou": h.s.Retry(ctx, h.Ana, id, cp.JoinKey),
		"chave vazia":          h.s.Finish(ctx, h.Ana, id, ""),
	} {
		if !errors.Is(err, cp.ErrNotFound) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

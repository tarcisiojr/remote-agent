package splits_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/cptest"
	"remote-agents/internal/controlplane/scm"
	"remote-agents/internal/protocol"
)

// inbox guarda os avisos que saíram da plataforma.
type inbox struct {
	mu   sync.Mutex
	sent []string
}

func (i *inbox) Notify(_ context.Context, _, text string) error {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.sent = append(i.sent, text)
	return nil
}

func (i *inbox) take(h *scene) string {
	h.Svc.Wait()
	i.mu.Lock()
	defer i.mu.Unlock()
	out := strings.Join(i.sent, "\n")
	i.sent = nil
	return out
}

// O MR que a pessoa manda abrir leva o texto de um agente: a autoria é dele, e o pedido, dela.
func TestOMRDaParteEDoAgente(t *testing.T) {
	h := newScene(t)
	req := request("api", "tela")
	req.Separate = true
	id := h.create(req)
	h.rounds(4)
	h.opened()
	h.pushed(id, "p1")
	h.must(h.s.Finish(ctx, h.Ana, id, "p1"))
	if _, err := h.s.KeepSeparate(ctx, h.Ana, id); err != nil {
		t.Fatal(err)
	}
	got := strings.Join(h.commands.Comments, "\n")
	for _, want := range []string{"Agente: Claude Code (autônomo)", "a pedido de " + h.Ana.Name} {
		if !strings.Contains(got, want) {
			t.Errorf("faltou %q em %s", want, got)
		}
	}
	opened := h.audited("merge_request.create")
	if len(opened) != 1 || !strings.Contains(opened[0], "aberto a pedido da pessoa") {
		t.Errorf("a auditoria: %v", opened)
	}
}

// O título e o motivo de uma falha são de um agente: só saem num aviso se a regra deixar.
func TestAvisosSemOTextoDoAgente(t *testing.T) {
	run := func(content bool) string {
		h := newScene(t)
		box := &inbox{}
		h.Svc.UseNotifier(box, "")
		if content {
			h.policy(func(p *cp.TeamPolicy) { p.Sharing.ChatContent = new(true) })
		}
		origin := cptest.RunningSandboxOn(t, h.Env, h.Ana, repo)
		req := request("segredo da api", "tela")
		_, err := h.s.Propose(ctx, origin.ID, req)
		h.must(err)
		id := h.create(req)
		h.rounds(3)
		h.must(h.Svc.Delete(ctx, h.Ana, h.part(id, "p1").SandboxID))
		h.Svc.Wait()
		h.round()
		return box.take(h)
	}
	if got := run(false); strings.Contains(got, "segredo") || strings.Contains(got, "Trocar o login") || !strings.Contains(got, "acme/api") || !strings.Contains(got, "falhou") {
		t.Errorf("de fábrica: %s", got)
	}
	if got := run(true); !strings.Contains(got, "segredo da api") || !strings.Contains(got, "Trocar o login") || !strings.Contains(got, "apagada") {
		t.Errorf("com a regra: %s", got)
	}
}

// A pessoa apagou o branch de base: vale o padrão, e não o que o agente propôs.
func TestABaseQueAPessoaConfirmou(t *testing.T) {
	h := newScene(t)
	origin := cp.Sandbox{ID: "sbx-origem", OwnerID: h.Ana.ID, Blueprint: "linux-claude", RepoURL: repo, Branch: "trabalho", State: cp.StateRunning}
	h.must(h.Store.CreateSandbox(ctx, origin, cp.Quota{}))
	id, err := h.s.Propose(ctx, origin.ID, request("api", "tela"))
	h.must(err)
	if got := h.split(id).Base; got != "trabalho" {
		t.Errorf("a proposta sai do branch da sandbox: %q", got)
	}
	if _, err := h.s.Confirm(ctx, h.Ana, id, request("api", "tela")); err != nil || h.split(id).Base != "" {
		t.Fatalf("confirmada sem base: %q %v", h.split(id).Base, err)
	}
	h.round()
	if sb, _ := h.Store.GetSandbox(ctx, h.part(id, "p1").SandboxID); sb.Branch != "" {
		t.Errorf("a parte nasceu de %q", sb.Branch)
	}
}

// Suspensa e religada entre duas rodadas, a parte continua: a rotina pode ver só o meio.
func TestParteReligadaDepressa(t *testing.T) {
	for _, state := range []cp.SandboxState{cp.StateSuspending, cp.StateResuming} {
		h := newScene(t)
		id := h.create(request("api", "tela"))
		h.rounds(4)
		h.opened()
		sandbox := h.part(id, "p1").SandboxID
		sb, err := h.Store.GetSandbox(ctx, sandbox)
		h.must(err)
		h.must(h.Store.UpdateSandbox(ctx, sandbox, cp.StateRunning, state, sb.ProviderRef, ""))
		h.round()
		if !h.part(id, "p1").Paused {
			t.Fatalf("%s: não anotou a pausa", state)
		}
		h.must(h.Store.UpdateSandbox(ctx, sandbox, state, cp.StateRunning, sb.ProviderRef, ""))
		h.relay.sessions[sandbox] = nil
		h.now = h.now.Add(time.Hour)
		h.round()
		if p := h.part(id, "p1"); p.State != cp.PartRunning || p.Paused {
			t.Errorf("%s: %+v", state, p)
		}
	}
}

// Ninguém perde a sandbox em que está trabalhando, e o que a pessoa terminou à mão conta.
func TestParteQueFalhouComAlguemLigado(t *testing.T) {
	h := newScene(t)
	id := h.create(request("api", "tela"))
	h.rounds(4)
	h.opened()
	sandbox := h.part(id, "p1").SandboxID
	on := func(want bool, when string) {
		t.Helper()
		h.round()
		sb, err := h.Store.GetSandbox(ctx, sandbox)
		h.must(err)
		if (sb.State == cp.StateRunning) != want {
			t.Fatalf("%s: a sandbox ficou %s", when, sb.State)
		}
	}
	h.now = h.now.Add(2 * time.Minute)
	h.relay.sessions[sandbox] = []protocol.SessionInfo{{Name: "minha", Attached: 1}}
	on(true, "com a pessoa ligada")
	if p := h.part(id, "p1"); p.State != cp.PartFailed || p.Released {
		t.Fatalf("o agente dela fechou: %+v", p)
	}
	h.relay.sessions[sandbox] = []protocol.SessionInfo{{Name: "minha", LastActivity: h.now}}
	on(true, "com trabalho de agora há pouco")
	h.relay.sessions[sandbox] = nil
	h.relay.terminals = map[string]map[string]int{sandbox: {"minha": 1}}
	on(true, "com um terminal aberto")
	h.relay.terminals = nil
	h.relay.silent = true
	on(true, "sem saber")

	h.pushed(id, "p1")
	if err := h.s.Finish(ctx, h.Bia, id, "p1"); err == nil {
		t.Error("outra pessoa concluiu")
	}
	h.must(h.s.Finish(ctx, h.Ana, id, "p1"))
	h.want(id, "running p1=done p2=running")
	if p := h.part(id, "p1"); p.Commit != commit {
		t.Errorf("sem o commit conferido: %+v", p)
	}
	h.relay.silent = false
	h.relay.sessions[sandbox] = []protocol.SessionInfo{{Name: "minha", Busy: true, LastActivity: h.now}}
	h.now = h.now.Add(time.Minute)
	on(false, "pronta, sem ninguém ligado")

	// Sem resposta do Relay, a espera tem fim; a cancelada não espera.
	h = newScene(t)
	id = h.create(request("api", "tela"))
	h.rounds(4)
	h.opened()
	h.finish(id, "p1")
	sandbox = h.part(id, "p1").SandboxID
	h.relay.silent = true
	h.now = h.now.Add(time.Minute)
	on(true, "pronta, sem saber")
	h.now = h.now.Add(20 * time.Minute)
	on(false, "depois do prazo")
	h.relay.silent = false
	sandbox = h.part(id, "p2").SandboxID
	h.relay.sessions[sandbox] = []protocol.SessionInfo{{Name: "parte", Attached: 1}}
	h.must(h.s.Cancel(ctx, h.Ana, id))
	on(false, "cancelada")

	// A que já tinha falhado também não espera, se a pessoa cancela tudo.
	h = newScene(t)
	id = h.create(request("api", "tela"))
	h.rounds(4)
	h.opened()
	sandbox = h.part(id, "p1").SandboxID
	h.now = h.now.Add(2 * time.Minute)
	h.relay.sessions[sandbox] = []protocol.SessionInfo{{Name: "minha", Attached: 1}}
	on(true, "falhou, com a pessoa ligada")
	h.must(h.s.Cancel(ctx, h.Ana, id))
	on(false, "falhou e foi cancelada")

	h = newScene(t)
	h.Prov.Fail = map[string]error{"create": errors.New("sem disco")}
	id = h.create(request("api", "tela"))
	h.rounds(3)
	if err := h.s.Finish(ctx, h.Ana, id, "p1"); err == nil {
		t.Error("concluiu sem conferir o branch")
	}
}

// O MR vai para onde a pessoa escolheu, também o que o agente abre.
func TestODestinoDoMR(t *testing.T) {
	for base, target := range map[string]string{"": "main", "versao-2": "versao-2"} {
		h := newScene(t)
		req := request("api", "tela")
		req.Separate, req.Base = true, base
		id := h.create(req)
		h.rounds(4)
		first := h.sessions.Created[0]
		if name := map[string]string{"": "o branch padrão", "versao-2": "o branch versao-2"}[base]; !strings.Contains(first, "O destino é "+name) {
			t.Errorf("o pedido não diz o destino %s: %s", name, first)
		}
		p := h.part(id, "p1")
		if err := h.tryMRTo(p.SandboxID, p.Ref(id).Branch(), "producao"); !errors.Is(err, cp.ErrInvalidInput) || !strings.Contains(err.Error(), target) {
			t.Errorf("outro destino: %v", err)
		}
		if base == "" { // sem saber qual é o padrão, não abre
			h.commands.Err = errors.New("fora do ar")
			if err := h.tryMRTo(p.SandboxID, p.Ref(id).Branch(), target); err == nil {
				t.Error("abriu sem conferir o destino")
			}
			h.commands.Err = nil
		}
		h.must(h.tryMRTo(p.SandboxID, p.Ref(id).Branch(), target))
	}
}

// A conta diz, antes de confirmar, o mesmo que a recusa: também o que as outras vão criar.
func TestContaDasSandboxes(t *testing.T) {
	h := newScene(t)
	h.limits(func(l *cp.Limits) { l.SandboxesPerUser = 6 })
	first := h.create(request("api", "tela")) // três sandboxes, nenhuma criada
	room, err := h.s.Room(ctx, h.Ana, 3, false)
	if err != nil || room != (cp.SplitRoom{Need: 4, Reserved: 3, Limit: 6, Missing: 1}) {
		t.Fatalf("%+v %v", room, err)
	}
	if _, err := h.s.Create(ctx, h.Ana, request("a", "b", "c")); !errors.Is(err, cp.ErrConflict) || !strings.Contains(err.Error(), "ainda vão criar 3") {
		t.Errorf("a soma das duas não cabe: %v", err)
	}
	h.rounds(3)
	if room, err = h.s.Room(ctx, h.Ana, 3, true); err != nil || room != (cp.SplitRoom{Need: 3, Have: 2, Reserved: 1, Limit: 6}) {
		t.Errorf("com duas criadas: %+v %v", room, err)
	}
	if room, _ := h.s.Room(ctx, h.Bia, 2, true); room.Have != 0 || room.Reserved != 0 {
		t.Errorf("a conta é de cada pessoa: %+v", room)
	}
	h.must(h.s.Cancel(ctx, h.Ana, first))
	if room, _ := h.s.Room(ctx, h.Ana, 2, true); room.Reserved != 0 {
		t.Errorf("cancelada, não cria mais: %+v", room)
	}
	if _, err := h.s.Room(ctx, h.Ana, cp.MaxSplitParts+1, true); !errors.Is(err, cp.ErrInvalidInput) {
		t.Errorf("partes demais: %v", err)
	}
	for _, method := range []string{"Limits", "ListSandboxes", "ListSplits"} {
		h.db.Fail(method)
		if _, err := h.s.Room(ctx, h.Ana, 2, true); err == nil {
			t.Errorf("%s fora do ar não é lugar de sobra", method)
		}
		h.db.Fail()
	}
}

// Refazer deixa o MR da tentativa anterior aberto, e a tela sabe dele.
func TestRefazerGuardaOMRAnterior(t *testing.T) {
	h := newScene(t)
	req := request("api", "tela")
	req.Separate = true
	id := h.create(req)
	h.rounds(4)
	h.opened()
	p := h.part(id, "p1")
	h.agentMR(p.SandboxID, p.Ref(id).Branch())
	h.must(h.Svc.Delete(ctx, h.Ana, p.SandboxID))
	h.Svc.Wait()
	h.round()
	h.must(h.s.Retry(ctx, h.Ana, id, "p1"))
	v, err := h.s.View(ctx, h.Ana, id)
	h.must(err)
	if got := v.Parts[0]; got.ChangeURL != "" || !slices.Equal(got.PastChanges, []string{"https://acme/api/mr/1"}) {
		t.Errorf("o MR anterior: %+v", got)
	}
}

// Sem a sandbox, a plataforma não abre o MR: diz de qual branch ele faltou.
func TestParteProntaSemSandbox(t *testing.T) {
	h := newScene(t)
	id := h.create(request("api", "tela"))
	h.rounds(4)
	h.opened()
	h.finish(id, "p1")
	h.finish(id, "p2")
	h.must(h.Svc.Delete(ctx, h.Ana, h.part(id, "p1").SandboxID))
	h.Svc.Wait()
	if v, _ := h.s.View(ctx, h.Ana, id); len(v.LeftOut) != 0 {
		t.Errorf("a etapa final ainda junta: %v", v.LeftOut)
	}
	v, err := h.s.KeepSeparate(ctx, h.Ana, id)
	if err != nil || !slices.Equal(v.LeftOut, []string{h.part(id, "p1").Ref(id).Branch()}) || v.Parts[1].ChangeURL == "" {
		t.Errorf("ficou de fora: %v %+v %v", v.LeftOut, v.Parts, err)
	}
}

// O MR abriu e a gravação do endereço se perdeu: a plataforma o encontra, e não abre outro.
func TestMRQueAPlataformaNaoGuardou(t *testing.T) {
	start := func() (*scene, string) {
		h := newScene(t)
		req := request("api", "tela")
		req.Separate = true
		id := h.create(req)
		h.rounds(4)
		h.opened()
		h.commands.Change = scm.Change{IID: 9, Open: true, SourceBranch: h.part(id, "p1").Ref(id).Branch(), URL: "https://git.example.com/acme/api/-/merge_requests/9"}
		return h, id
	}
	h, id := start()
	h.commands.FakeReviews.Fails = map[string]error{"OpenChanges": errors.New("fora do ar")}
	if err := h.s.FinishPart(ctx, h.pushed(id, "p1"), "Fiz"); err == nil {
		t.Error("sem saber se há MR, terminou")
	}
	h.commands.FakeReviews.Fails = nil
	h.finish(id, "p1")
	if p := h.part(id, "p1"); p.State != cp.PartDone || p.ChangeURL != h.commands.Change.URL {
		t.Errorf("pelo agente: %+v", p)
	}

	h, id = start()
	h.pushed(id, "p1")
	h.must(h.s.Finish(ctx, h.Ana, id, "p1"))
	if _, err := h.s.KeepSeparate(ctx, h.Ana, id); err != nil || h.part(id, "p1").ChangeURL != h.commands.Change.URL || len(h.commands.Comments) != 0 {
		t.Errorf("pela pessoa: %+v %v %v", h.part(id, "p1"), h.commands.Comments, err)
	}

	h, id = start()
	h.commands.Change.Fork = true
	if err := h.s.FinishPart(ctx, h.pushed(id, "p1"), "Fiz"); !errors.Is(err, cp.ErrConflict) {
		t.Errorf("o MR de um fork não é o da parte: %v", err)
	}
}

// A etapa final junta o que foi conferido, e não o que o branch tiver depois.
func TestAEtapaFinalRecebeOsCommits(t *testing.T) {
	h := newScene(t)
	id := h.create(request("api", "tela"))
	h.rounds(4)
	h.opened()
	h.finish(id, "p1")
	h.finish(id, "p2")
	h.rounds(3)
	last := h.sessions.Created[len(h.sessions.Created)-1]
	for _, key := range []string{"p1", "p2"} {
		if want := "- " + h.part(id, key).Ref(id).Branch() + ", commit " + commit + ": "; !strings.Contains(last, want) {
			t.Errorf("faltou %q em %s", want, last)
		}
	}
	notes, err := h.s.PartNotes(ctx, h.part(id, cp.JoinKey).SandboxID)
	if err != nil || notes[0].Commit != commit {
		t.Errorf("os relatos: %+v %v", notes, err)
	}
}

func TestRepositorioVazio(t *testing.T) {
	h := newScene(t)
	h.commands.Empty = true
	if _, err := h.s.Create(ctx, h.Ana, request("api", "tela")); !errors.Is(err, cp.ErrInvalidInput) || !strings.Contains(err.Error(), "vazio") {
		t.Errorf("sem commits: %v", err)
	}
	h.commands.Empty, h.commands.Err = false, errors.New("fora do ar")
	if _, err := h.s.Create(ctx, h.Ana, request("api", "tela")); err == nil {
		t.Error("sem saber de onde partir, começou")
	}
	req := request("api", "tela")
	req.Base = "versao-2"
	h.create(req) // o branch a pessoa já disse
}

// A parte lê a memória e não grava; a etapa final, que a pessoa revisa, grava.
func TestUmaParteNaoGravaNaMemoria(t *testing.T) {
	h := newScene(t)
	h.must(h.Memories.SetEnabled(ctx, h.Ana, true))
	for _, key := range []string{"p1", cp.JoinKey} {
		id := "sbx-" + key
		h.must(h.Store.CreateSandbox(ctx, cp.Sandbox{ID: id, OwnerID: h.Ana.ID, Blueprint: "linux-claude", RepoURL: repo, State: cp.StateRunning, OriginTask: "spl-a1-" + key + "-1"}, cp.Quota{}))
		mem, err := h.Memories.ForAgent(ctx, id)
		if err != nil || !mem.Enabled || mem.ReadOnly != (key == "p1") {
			t.Errorf("%s: %+v %v", key, mem, err)
		}
	}
}

// O teto da origem é o de quando cada parte nasce, com os times e a rede exata que ela tem.
func TestOTetoDaOrigemQuandoAParteNasce(t *testing.T) {
	h := newScene(t)
	origin := cp.Sandbox{
		ID: "sbx-origem", OwnerID: h.Ana.ID, Blueprint: "linux-claude", RepoURL: repo, State: cp.StateRunning, OriginTeam: "time-a", AccountTeam: "time-b",
		NetworkLimit: []string{"npm.example.com", "x.example.com"}, NetworkLimitExact: []string{"npm.example.com"},
	}
	h.must(h.Store.CreateSandbox(ctx, origin, cp.Quota{}))
	req := request("api", "tela")
	req.SandboxID = origin.ID
	id := h.create(req)
	h.round()
	sb, err := h.Store.GetSandbox(ctx, h.part(id, "p1").SandboxID)
	h.must(err)
	if sb.OriginTeam != "time-a" || sb.AccountTeam != "time-b" || !slices.Equal(sb.NetworkLimit, origin.NetworkLimit) || !slices.Equal(sb.NetworkLimitExact, origin.NetworkLimitExact) {
		t.Errorf("herdou: %+v", sb)
	}
	// A origem perdeu alcance antes de a segunda nascer.
	h.must(h.Store.DeleteSandbox(ctx, origin.ID))
	origin.NetworkLimit, origin.NetworkLimitExact = []string{"x.example.com"}, nil
	h.must(h.Store.CreateSandbox(ctx, origin, cp.Quota{}))
	h.round()
	if sb, err = h.Store.GetSandbox(ctx, h.part(id, "p2").SandboxID); err != nil || !slices.Equal(sb.NetworkLimit, []string{"x.example.com"}) || len(sb.NetworkLimitExact) != 0 {
		t.Errorf("a segunda: %+v %v", sb, err)
	}
}

// Quem fala por uma parte é a sandbox da tentativa de agora.
func TestSoASandboxDeAgoraConclui(t *testing.T) {
	h := newScene(t)
	id := h.create(request("api", "tela"))
	h.rounds(4)
	good := h.part(id, "p1")
	set := func(change func(*cp.SplitPart)) {
		sp := h.split(id)
		p, _ := sp.Find("p1")
		*p = good
		change(p)
		_, err := h.Store.PutSplit(ctx, sp)
		h.must(err)
	}
	h.pushed(id, "p1")
	for name, change := range map[string]func(*cp.SplitPart){
		"outra sandbox":   func(p *cp.SplitPart) { p.SandboxID = "sbx-outra" },
		"outra tentativa": func(p *cp.SplitPart) { p.Attempt = 2 },
	} {
		set(change)
		if err := h.s.FinishPart(ctx, good.SandboxID, "Fiz"); !errors.Is(err, cp.ErrConflict) || !strings.Contains(err.Error(), "já terminou") {
			t.Errorf("%s: %v", name, err)
		}
	}
	// Refeita entre a conferência do branch e a gravação.
	set(func(*cp.SplitPart) {})
	var reads atomic.Int32
	h.db.Before = func(method string) {
		if method == "GetSplit" && reads.Add(1) == 2 {
			set(func(p *cp.SplitPart) { p.Attempt = 2 })
		}
	}
	err := h.s.FinishPart(ctx, good.SandboxID, "Fiz")
	h.db.Before = nil
	if p := h.part(id, "p1"); err == nil || p.State != cp.PartRunning {
		t.Errorf("o fim de uma tentativa valeu para outra: %+v %v", p, err)
	}
}

// Dois "Refazer" ao mesmo tempo são uma tentativa só.
func TestDoisRefazerAoMesmoTempo(t *testing.T) {
	h := newScene(t)
	id := h.create(request("api", "tela"))
	h.rounds(3)
	h.must(h.Svc.Delete(ctx, h.Ana, h.part(id, "p1").SandboxID))
	h.Svc.Wait()
	h.round()
	var reads atomic.Int32
	h.db.Before = func(method string) {
		if method == "GetSplit" && reads.Add(1) == 2 { // o outro clique gravou antes
			h.must(h.s.Retry(ctx, h.Ana, id, "p1"))
			sp := h.split(id)
			p, _ := sp.Find("p1")
			p.State = cp.PartFailed // e já falhou de novo
			_, err := h.Store.PutSplit(ctx, sp)
			h.must(err)
		}
	}
	err := h.s.Retry(ctx, h.Ana, id, "p1")
	h.db.Before = nil
	if p := h.part(id, "p1"); !errors.Is(err, cp.ErrConflict) || p.Attempt != 2 {
		t.Errorf("tentativa %d: %v", p.Attempt, err)
	}
}

// Quem já terminou não abre outro MR.
func TestMRDeParteEncerrada(t *testing.T) {
	h := newScene(t)
	req := request("api", "tela")
	req.Separate = true
	id := h.create(req)
	h.rounds(4)
	p := h.part(id, "p1")
	h.must(h.s.Skip(ctx, h.Ana, id, "p1"))
	if err := h.tryMR(p.SandboxID, p.Ref(id).Branch()); err == nil || len(h.commands.Comments) != 0 {
		t.Errorf("a dispensada abriu: %v", err)
	}
}

// Parada enquanto a sandbox subia, por uma restauração, a parte não abre o agente.
func TestParadaAntesDeAbrirOAgente(t *testing.T) {
	h := newScene(t)
	id := h.create(request("api", "tela"))
	h.round()
	var once atomic.Bool
	h.db.Before = func(method string) {
		if method == "GetSplit" && !once.Swap(true) {
			sp := h.split(id)
			sp.Held = true
			_, err := h.Store.PutSplit(ctx, sp)
			h.must(err)
		}
	}
	_ = h.s.Round(ctx)
	h.Svc.Wait()
	h.db.Before = nil
	if len(h.sessions.Created) != 0 {
		t.Errorf("abriu %v", h.sessions.Created)
	}
}

// Num time, as partes trabalham com a conta dele, como toda tarefa que anda sozinha.
func TestAContaDoTimeVemAntes(t *testing.T) {
	h := newScene(t)
	h.Team(t, "time", map[*cp.User]cp.TeamRole{&h.Ana: cp.TeamMember})
	h.must(h.Store.CreateConnection(ctx, cp.Connection{ID: "con-time", TeamID: "time", Provider: cp.ProviderGitLab, Name: "Time", BaseURL: "https://git.example.com", Username: "time", Repositories: cp.RepoRule{Only: []string{"git.example.com/acme"}}}, 0))
	h.policy(func(p *cp.TeamPolicy) { p.TeamAccounts = true })
	req := request("api", "tela")
	req.TeamID = "time"
	if got := h.split(h.create(req)).ConnectionID; got != "con-time" {
		t.Errorf("a conta: %q", got)
	}
}

// O blueprint que as regras não deixam é recusado antes de começar.
func TestBlueprintForaDasRegras(t *testing.T) {
	h := newScene(t)
	h.must(h.Store.CreateBlueprint(ctx, cp.Blueprint{ID: "bp-docker", Name: "Docker", Docker: true, Source: cp.BlueprintSnapshot}))
	h.policy(func(p *cp.TeamPolicy) { p.Sandbox.Docker = new(false) })
	req := request("api", "tela")
	req.Blueprint = "bp-docker"
	if _, err := h.s.Create(ctx, h.Ana, req); !errors.Is(err, cp.ErrInvalidInput) || !strings.Contains(err.Error(), "Docker") {
		t.Errorf("começou: %v", err)
	}
}

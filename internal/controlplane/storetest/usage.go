package storetest

import (
	"errors"
	"fmt"
	"math"
	"reflect"
	"sync"
	"testing"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/authorship"
)

// UsageBench é um Store vazio e um jeito de fazer o tempo do uso passar.
type UsageBench struct {
	cp.Store
	// Elapse leva d para trás tudo o que o uso já registrou: é como esperar d.
	Elapse func(t *testing.T, d time.Duration)
}

// RunUsage é o contrato de cp.UsageStore.
func RunUsage(t *testing.T, newBench func(t *testing.T) UsageBench) {
	for name, test := range map[string]func(*usageTest){
		"tempo e recursos":                 testUsageTime,
		"só o que está ligado":             testUsageOnlyRunning,
		"trecho simultâneo":                testUsageRace,
		"repetir não muda":                 testUsageIdempotent,
		"o que se apaga continua contado":  testUsageSurvivesDeletion,
		"mudança de time":                  testUsageTeamChange,
		"mudança de tamanho":               testUsageResize,
		"EditorNoNavegador":                testUsageWebEditor,
		"reserva e tarefa":                 testUsageKinds,
		"tarefas":                          testUsageTasks,
		"troca de sandbox":                 testUsageMove,
		"bordas do período":                testUsageEdges,
		"pessoas ativas":                   testUsagePeople,
		"sessões":                          testUsageSessions,
		"queda":                            testUsageOutage,
		"recursos desconhecidos":           testUsageUnknown,
		"retenção":                         testUsagePurge,
		"alcance da consulta":              testUsageReach,
		"aberto igual ao que está ligado":  testUsageOpenRunsMatch,
		"tarefa reparada ao subir de novo": testUsageTaskRepair,
	} {
		t.Run(name, func(t *testing.T) {
			b := newBench(t)
			u := &usageTest{T: t, UsageBench: b}
			u.ana = u.person("Ana")
			u.bia = u.person("Bia")
			test(u)
		})
	}
}

type usageTest struct {
	*testing.T
	UsageBench
	ana, bia string
}

func (u *usageTest) must(err error) {
	u.Helper()
	if err != nil {
		u.Fatal(err)
	}
}

func (u *usageTest) person(name string) string {
	p, err := u.UpsertUser(ctx, cp.User{Subject: "uso|" + name, Email: name + "@example.com", Name: name, Role: cp.RoleDev})
	u.must(err)
	return p.ID
}

func (u *usageTest) team(id string, members ...string) {
	u.must(u.CreateTeam(ctx, cp.Team{ID: id, Name: id, Policy: cp.Unrestricted}))
	for _, m := range members {
		u.must(u.AddMember(ctx, id, m, cp.TeamMember))
	}
}

// on cria a sandbox e a liga com 2 vCPU e 4 GB.
func (u *usageTest) on(sb cp.Sandbox) {
	u.Helper()
	sb.Blueprint, sb.State = "linux", cp.StateProvisioning
	u.must(u.CreateSandbox(ctx, sb, cp.Quota{}))
	u.must(u.SetSandboxResources(ctx, sb.ID, 2, 4096))
	u.move(sb.ID, cp.StateProvisioning, cp.StateRunning)
}

func (u *usageTest) move(id string, states ...cp.SandboxState) {
	u.Helper()
	for i := range len(states) - 1 {
		u.must(u.UpdateSandbox(ctx, id, states[i], states[i+1], "", ""))
	}
}

func (u *usageTest) off(id string) {
	u.Helper()
	u.move(id, cp.StateRunning, cp.StateSuspending, cp.StateSuspended)
}

func (u *usageTest) trigger(id, owner, team string) {
	u.Helper()
	u.must(u.CreateTrigger(ctx, cp.Trigger{ID: id, Provider: cp.ProviderSchedule, OwnerID: owner, TeamID: team, Blueprint: "linux", PermissionMode: "autonomous"}))
}

func (u *usageTest) wait(d time.Duration) { u.Helper(); u.Elapse(u.T, d) }

// read soma os últimos 500 dias, num dia só.
func (u *usageTest) read(q cp.UsageQuery) cp.UsageReport {
	u.Helper()
	if q.Edges == nil {
		q.Edges = []time.Time{time.Now().AddDate(0, 0, -500), time.Now().Add(time.Hour)}
	}
	r, err := u.Usage(ctx, q)
	u.must(err)
	return r
}

// hours confere horas ligadas, vCPU·h e GB·h; o teste gasta segundos de verdade.
func (u *usageTest) hours(what string, got cp.UsageTime, run, cpu, gb float64) {
	u.Helper()
	for unit, v := range map[string][2]float64{
		"h": {got.Seconds / 3600, run}, "vCPU·h": {got.CPUSeconds / 3600, cpu}, "GB·h": {got.MemoryMBSeconds / 1024 / 3600, gb},
	} {
		if math.Abs(v[0]-v[1]) > 0.1 {
			u.Errorf("%s: %.3f %s, esperado %.3f", what, v[0], unit, v[1])
		}
	}
}

func sum(g *cp.UsageTally) (out cp.UsageTime) {
	if g != nil {
		for _, t := range g.Time {
			out.Add(t)
		}
	}
	return out
}

func testUsageTime(u *usageTest) {
	u.on(cp.Sandbox{ID: "sbx-1", OwnerID: u.ana})
	u.wait(2 * time.Hour)
	u.off("sbx-1")
	u.wait(5 * time.Hour)
	r := u.read(cp.UsageQuery{})
	u.hours("2 h ligada", sum(r.Total), 2, 4, 8)
	u.hours("no dia", r.Days[0], 2, 4, 8)
	u.hours("da pessoa", r.Total.Time[cp.UsageByPerson], 2, 4, 8)
	u.hours("pessoal", sum(r.Teams[""]), 2, 4, 8)
	if r.UnknownResources || time.Since(r.Since) < 7*time.Hour {
		u.Errorf("resposta: %+v", r)
	}
	sb, err := u.GetSandbox(ctx, "sbx-1")
	if err != nil || sb.CPUs != 2 || sb.MemoryMB != 4096 {
		u.Errorf("a sandbox guarda o que reservou: %+v %v", sb, err)
	}
	if err := u.SetWebEditorResources(ctx, "sbx-nenhuma", 1, 1); !errors.Is(err, cp.ErrNotFound) {
		u.Errorf("editor de sandbox que não existe: %v", err)
	}
	if err := u.SetSandboxResources(ctx, "sbx-nenhuma", 1, 1); !errors.Is(err, cp.ErrNotFound) {
		u.Errorf("sandbox inexistente: %v", err)
	}
}

func testUsageOnlyRunning(u *usageTest) {
	u.must(u.CreateSandbox(ctx, cp.Sandbox{ID: "sbx-1", OwnerID: u.ana, Blueprint: "linux", State: cp.StateProvisioning, CPUs: 2, MemoryMB: 4096}, cp.Quota{}))
	u.wait(time.Hour)
	u.move("sbx-1", cp.StateProvisioning, cp.StateRunning)
	u.wait(time.Hour)
	u.move("sbx-1", cp.StateRunning, cp.StateSuspending)
	u.wait(time.Hour)
	u.move("sbx-1", cp.StateSuspending, cp.StateSuspended)
	u.wait(time.Hour)
	u.must(u.ResumeSandbox(ctx, "sbx-1", cp.StateSuspended, 0))
	u.wait(time.Hour)
	u.move("sbx-1", cp.StateResuming, cp.StateRunning)
	u.wait(2 * time.Hour)
	u.move("sbx-1", cp.StateRunning, cp.StateFailed)
	u.wait(time.Hour)
	u.hours("só os trechos ligados", sum(u.read(cp.UsageQuery{}).Total), 3, 6, 12)
}

// Muda o estado, o time e os recursos ao mesmo tempo, e confere que os trechos
// não se sobrepõem.
func testUsageRace(u *usageTest) {
	u.team("t1", u.ana)
	u.on(cp.Sandbox{ID: "sbx-1", OwnerID: u.ana, TeamID: "t1"})
	u.wait(time.Hour)
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Go(func() {
			for j := range 5 {
				_ = u.UpdateSandbox(ctx, "sbx-1", cp.StateRunning, cp.StateSuspending, "", "")
				_ = u.UpdateSandbox(ctx, "sbx-1", cp.StateSuspending, cp.StateSuspended, "", "")
				_ = u.SetSandboxResources(ctx, "sbx-1", 1+(i+j)%4, 4096)
				_ = u.UpdateSandbox(ctx, "sbx-1", cp.StateSuspended, cp.StateResuming, "", "")
				_ = u.UpdateSandbox(ctx, "sbx-1", cp.StateResuming, cp.StateRunning, "", "")
			}
		})
	}
	wg.Go(func() { _ = u.RemoveMember(ctx, "t1", u.ana) })
	wg.Wait()
	sb, err := u.GetSandbox(ctx, "sbx-1")
	u.must(err)
	before := sum(u.read(cp.UsageQuery{}).Total).Seconds
	u.wait(time.Hour)
	grew := sum(u.read(cp.UsageQuery{}).Total).Seconds - before
	want := 0.0
	if sb.State == cp.StateRunning {
		want = 3600
	}
	if math.Abs(grew-want) > 300 {
		u.Errorf("%s: em 1 h o uso cresceu %.0f s, esperado %.0f", sb.State, grew, want)
	}
	if before < 3600 || before > 3900 {
		u.Errorf("trechos sobrepostos ou perdidos: %.0f s", before)
	}
}

func testUsageIdempotent(u *usageTest) {
	u.on(cp.Sandbox{ID: "sbx-1", OwnerID: u.ana})
	u.wait(time.Hour)
	edges := []time.Time{time.Now().Add(-24 * time.Hour), time.Now().Add(-time.Minute)}
	before := u.read(cp.UsageQuery{Edges: edges})
	for range 3 {
		_, err := u.StartUsage(ctx)
		u.must(err)
		u.must(u.SetSandboxResources(ctx, "sbx-1", 2, 4096))
		u.move("sbx-1", cp.StateRunning, cp.StateRunning)
	}
	if after := u.read(cp.UsageQuery{Edges: edges}); !reflect.DeepEqual(before.Total, after.Total) {
		u.Errorf("repetir mudou o uso: %+v → %+v", before.Total, after.Total)
	}
}

func testUsageSurvivesDeletion(u *usageTest) {
	u.team("t1", u.ana)
	u.team("t2", u.bia)
	u.trigger("trg-1", u.ana, "t1")
	u.on(cp.Sandbox{ID: "sbx-1", OwnerID: u.ana, TeamID: "t1"})
	u.on(cp.Sandbox{ID: "sbx-2", OwnerID: u.bia, TeamID: "t2"})
	u.must(u.CreateTask(ctx, cp.Task{ID: "tsk-1", TriggerID: "trg-1", OwnerID: u.ana, State: cp.TaskDone}))
	u.must(u.PutSessionMark(ctx, cp.SessionMark{SandboxID: "sbx-1", Session: "s1", Mark: authorship.Mark{Agent: "A", Mode: authorship.Assisted}}))
	u.wait(time.Hour)
	u.off("sbx-1")
	u.off("sbx-2")
	before := u.read(cp.UsageQuery{})
	u.must(u.DeleteSandbox(ctx, "sbx-1"))
	u.must(u.DeleteSandbox(ctx, "sbx-2"))
	u.must(u.DeleteTrigger(ctx, "trg-1"))
	u.must(u.DeleteTeam(ctx, "t1"))
	u.must(u.DeleteTeam(ctx, "t2"))
	if err := u.DeleteTeam(ctx, "t1"); !errors.Is(err, cp.ErrNotFound) {
		u.Errorf("apagar de novo: %v", err)
	}
	after := u.read(cp.UsageQuery{})
	if !reflect.DeepEqual(before.Total, after.Total) {
		u.Errorf("apagar mudou o total: %+v → %+v", before.Total, after.Total)
	}
	// Os dois times viram uma linha só, sem dizer quais eram.
	gone := after.Teams[cp.UsageDeletedTeams]
	if len(after.Teams) != 1 || gone == nil || gone.ActivePeople != 2 || !reflect.DeepEqual(gone, after.Total) {
		u.Errorf("times apagados: %+v", after.Teams)
	}
}

func testUsageTeamChange(u *usageTest) {
	u.team("t1", u.ana, u.bia)
	u.team("t2", u.ana)
	u.trigger("trg-1", u.ana, "t1")
	u.on(cp.Sandbox{ID: "sbx-a", OwnerID: u.ana, TeamID: "t1"})
	u.on(cp.Sandbox{ID: "sbx-b", OwnerID: u.bia, TeamID: "t1"})
	u.must(u.CreateTask(ctx, cp.Task{ID: "tsk-1", TriggerID: "trg-1", OwnerID: u.ana, SandboxID: "sbx-a", State: cp.TaskRunning}))
	u.wait(time.Hour)
	// O agendamento muda de time, e a sandbox da execução vai junto.
	old, err := u.GetTrigger(ctx, "trg-1")
	u.must(err)
	next := old
	next.TeamID = "t2"
	u.must(u.UpdateSchedule(ctx, old, next))
	u.wait(time.Hour)
	// Bia sai do time com a sandbox ligada.
	u.must(u.RemoveMember(ctx, "t1", u.bia))
	u.wait(time.Hour)
	u.must(u.DeleteTeam(ctx, "t2"))
	u.wait(time.Hour)
	r := u.read(cp.UsageQuery{})
	u.hours("a soma não muda", sum(r.Total), 8, 16, 32)
	u.hours("t1: 1 h da Ana e 2 h da Bia", sum(r.Teams["t1"]), 3, 6, 12)
	u.hours("t2, apagado: 2 h", sum(r.Teams[cp.UsageDeletedTeams]), 2, 4, 8)
	u.hours("pessoal: 1 h da Ana e 2 h da Bia", sum(r.Teams[""]), 3, 6, 12)
	// A tarefa fica no time em que foi criada.
	if n := r.Teams["t1"].Tasks[cp.TaskRunning]; n != 1 {
		u.Errorf("tarefa: %+v", r.Teams["t1"].Tasks)
	}
}

func testUsageResize(u *usageTest) {
	u.on(cp.Sandbox{ID: "sbx-1", OwnerID: u.ana})
	u.wait(time.Hour)
	u.off("sbx-1")
	u.must(u.ResumeSandbox(ctx, "sbx-1", cp.StateSuspended, 0))
	u.must(u.SetSandboxResources(ctx, "sbx-1", 8, 16384))
	u.move("sbx-1", cp.StateResuming, cp.StateRunning)
	u.wait(time.Hour)
	u.hours("cada trecho com o seu tamanho", sum(u.read(cp.UsageQuery{}).Total), 2, 10, 20)
	u.must(u.SetSandboxResources(ctx, "sbx-1", 1, 1024)) // ligada: divide na hora
	u.wait(time.Hour)
	u.hours("mudou ligada", sum(u.read(cp.UsageQuery{}).Total), 3, 11, 21)
}

// O editor no navegador soma ao que a sandbox reserva enquanto está aberto.
func testUsageWebEditor(u *usageTest) {
	u.on(cp.Sandbox{ID: "sbx-1", OwnerID: u.ana})
	u.wait(time.Hour)
	u.must(u.SetWebEditorResources(ctx, "sbx-1", 2, 2048))
	u.wait(time.Hour)
	u.must(u.SetWebEditorResources(ctx, "sbx-1", 0, 0))
	u.wait(time.Hour)
	u.hours("com o editor por uma hora", sum(u.read(cp.UsageQuery{}).Total), 3, 8, 14)
	// A partida começa sem editor nenhum.
	u.must(u.SetWebEditorResources(ctx, "sbx-1", 2, 2048))
	_, err := u.StartUsage(ctx)
	u.must(err)
	sb, err := u.GetSandbox(ctx, "sbx-1")
	u.must(err)
	if sb.WebEditorCPUs != 0 || sb.WebEditorMemoryMB != 0 || sb.CPUs != 2 {
		u.Errorf("depois da partida: %+v", sb)
	}
	u.wait(time.Hour)
	u.hours("depois da partida", sum(u.read(cp.UsageQuery{}).Total), 4, 10, 18)
}

func testUsageKinds(u *usageTest) {
	u.trigger("trg-1", u.ana, "")
	u.on(cp.Sandbox{ID: "sbx-r", OwnerID: u.ana, Pool: "trg-1"})
	u.wait(time.Hour)
	sb, err := u.ClaimWarmSandbox(ctx, "trg-1", "linux", "", 0)
	u.must(err)
	u.must(u.CreateTask(ctx, cp.Task{ID: "tsk-1", TriggerID: "trg-1", OwnerID: u.ana, State: cp.TaskStarting}))
	u.must(u.UpdateTask(ctx, "tsk-1", sb.ID, "s", cp.TaskRunning, ""))
	u.wait(2 * time.Hour)
	// Sem reserva: a tarefa só é ligada à sandbox depois de ela existir.
	u.on(cp.Sandbox{ID: "sbx-t", OwnerID: u.ana})
	u.wait(time.Hour)
	u.must(u.CreateTask(ctx, cp.Task{ID: "tsk-2", TriggerID: "trg-1", OwnerID: u.ana, SandboxID: "sbx-t", State: cp.TaskRunning}))
	r := u.read(cp.UsageQuery{})
	u.hours("reserva", r.Total.Time[cp.UsageByReserve], 1, 2, 4)
	u.hours("tarefa", r.Total.Time[cp.UsageByTask], 4, 8, 16)
	u.hours("pessoa", r.Total.Time[cp.UsageByPerson], 0, 0, 0)
	if r.Total.ActivePeople != 0 {
		u.Errorf("tarefa e reserva não fazem ninguém ativo: %d", r.Total.ActivePeople)
	}
	// A reserva que cede a vaga também termina.
	u.on(cp.Sandbox{ID: "sbx-c", OwnerID: u.bia, Pool: "trg-1"})
	u.must(u.YieldReserve(ctx, "sbx-c", "trg-1", cp.StateRunning, cp.StateSuspending))
	u.wait(3 * time.Hour)
	u.hours("reserva que cedeu", u.read(cp.UsageQuery{OwnerID: u.bia}).Total.Time[cp.UsageByReserve], 0, 0, 0)
}

func (u *usageTest) tasks(what string, want map[string]int) {
	u.Helper()
	if got := u.read(cp.UsageQuery{}).Total.Tasks; !reflect.DeepEqual(got, want) {
		u.Errorf("%s: %v, esperado %v", what, got, want)
	}
}

func testUsageTasks(u *usageTest) {
	u.trigger("trg-1", u.ana, "")
	task := func(id string, iid int, state string) {
		u.Helper()
		u.must(u.CreateTask(ctx, cp.Task{ID: id, TriggerID: "trg-1", OwnerID: u.ana, IssueIID: iid, State: state}))
	}
	task("tsk-1", 1, cp.TaskStarting)
	u.must(u.WaitTask(ctx, "tsk-1", cp.Wait{Pending: "", Detail: "sem vaga"}))
	u.tasks("esperando", map[string]int{cp.TaskWaiting: 1})
	u.must(u.WaitTask(ctx, "tsk-1", cp.Wait{Pending: "", Detail: "ainda sem vaga"}))
	_, err := u.StartWaiting(ctx, "tsk-1")
	u.must(err)
	u.tasks("começando", map[string]int{cp.TaskStarting: 1})
	if _, err := u.StartWaiting(ctx, "tsk-1"); !errors.Is(err, cp.ErrNotFound) {
		u.Errorf("já saiu da espera: %v", err)
	}
	u.must(u.UpdateTask(ctx, "tsk-1", "", "", cp.TaskFailed, "x"))
	u.tasks("falhou", map[string]int{cp.TaskFailed: 1})
	u.must(u.UpdateTask(ctx, "tsk-1", "", "", cp.TaskRunning, "")) // recomeçou
	u.tasks("recomeçar não cria outra", map[string]int{cp.TaskRunning: 1})
	task("tsk-2", 2, cp.TaskDone)
	task("tsk-3", 3, cp.TaskFailed)
	u.must(u.DeleteTrigger(ctx, "trg-1"))
	u.tasks("sem o gatilho", map[string]int{cp.TaskStopped: 1, cp.TaskDone: 1, cp.TaskFailed: 1})
}

func testUsageMove(u *usageTest) {
	u.trigger("trg-1", u.ana, "")
	u.on(cp.Sandbox{ID: "sbx-velha", OwnerID: u.ana})
	u.must(u.CreateTask(ctx, cp.Task{ID: "tsk-1", TriggerID: "trg-1", OwnerID: u.ana, SandboxID: "sbx-velha", State: cp.TaskRunning}))
	u.wait(time.Hour)
	u.off("sbx-velha")
	u.on(cp.Sandbox{ID: "sbx-nova", OwnerID: u.ana, OriginTask: "tsk-1"})
	u.must(u.DeleteSandbox(ctx, "sbx-velha"))
	u.tasks("sem a sandbox antiga", map[string]int{cp.TaskStopped: 1})
	u.must(u.UpdateTask(ctx, "tsk-1", "sbx-nova", "s", cp.TaskRunning, ""))
	u.tasks("na nova", map[string]int{cp.TaskRunning: 1})
	u.wait(time.Hour)
	u.hours("as duas são da tarefa", u.read(cp.UsageQuery{}).Total.Time[cp.UsageByTask], 2, 4, 8)
	// Apagada ligada, o trecho termina ali.
	u.must(u.DeleteSandbox(ctx, "sbx-nova"))
	u.wait(5 * time.Hour)
	u.hours("apagada", sum(u.read(cp.UsageQuery{}).Total), 2, 4, 8)
}

func testUsageEdges(u *usageTest) {
	u.on(cp.Sandbox{ID: "sbx-1", OwnerID: u.ana})
	u.wait(10 * time.Hour)
	now := time.Now()
	at := func(h float64) time.Time { return now.Add(time.Duration(h * float64(time.Hour))) }
	r := u.read(cp.UsageQuery{Edges: []time.Time{at(-12), at(-8), at(-7), at(-1), at(3), at(27)}})
	for i, want := range []float64{2, 1, 6, 1, 0} { // o aberto vai até agora
		u.hours(fmt.Sprintf("dia %d", i), r.Days[i], want, 2*want, 4*want)
	}
	u.hours("total", sum(r.Total), 10, 20, 40)
	u.hours("só a parte de dentro", sum(u.read(cp.UsageQuery{Edges: []time.Time{at(-6), at(-4)}}).Total), 2, 4, 8)
	for name, edges := range map[string][]time.Time{"antes": {at(-30), at(-20)}, "no futuro": {at(1), at(2)}} {
		if r := u.read(cp.UsageQuery{Edges: edges}); r.Total.ActivePeople != 0 || sum(r.Total) != (cp.UsageTime{}) || len(r.Teams) != 0 {
			u.Errorf("%s: %+v", name, r.Total)
		}
	}
}

func testUsagePeople(u *usageTest) {
	u.team("t1", u.ana, u.bia)
	u.team("t2", u.ana)
	u.on(cp.Sandbox{ID: "sbx-1", OwnerID: u.ana, TeamID: "t1"})
	u.on(cp.Sandbox{ID: "sbx-2", OwnerID: u.ana, TeamID: "t2"})
	u.on(cp.Sandbox{ID: "sbx-3", OwnerID: u.bia, TeamID: "t1", OriginTask: "tsk-x"})
	u.wait(time.Hour)
	check := func(what string, all, t1, t2 int) {
		u.Helper()
		r := u.read(cp.UsageQuery{})
		if got := [3]int{r.Total.ActivePeople, r.Teams["t1"].ActivePeople, r.Teams["t2"].ActivePeople}; got != [3]int{all, t1, t2} {
			u.Errorf("%s: %v, esperado %v", what, got, [3]int{all, t1, t2})
		}
	}
	check("Ana conta uma vez na organização; a tarefa da Bia não conta", 1, 1, 1)
	mark := func(mode authorship.Mode) {
		u.must(u.PutSessionMark(ctx, cp.SessionMark{SandboxID: "sbx-3", Session: "s", Mark: authorship.Mark{Agent: "A", Mode: mode}}))
	}
	mark(authorship.Autonomous)
	check("sessão autônoma não conta", 1, 1, 1)
	mark(authorship.Assisted)
	check("a sessão que ela abre conta", 2, 2, 1)
	u.must(u.SetUserAccess(ctx, u.bia, cp.RoleDev, true))
	check("bloqueada, continua no histórico", 2, 2, 1)
}

func testUsageSessions(u *usageTest) {
	u.team("t1", u.ana)
	u.on(cp.Sandbox{ID: "sbx-1", OwnerID: u.ana, TeamID: "t1"})
	open := func(session, agent string, mode authorship.Mode) {
		u.must(u.PutSessionMark(ctx, cp.SessionMark{SandboxID: "sbx-1", Session: session, Mark: authorship.Mark{Agent: agent, Mode: mode}}))
	}
	open("s1", "A", authorship.Assisted)
	open("s1", "A", authorship.Assisted) // outra, com o mesmo nome
	open("s2", "B", authorship.Autonomous)
	if err := u.PutSessionMark(ctx, cp.SessionMark{SandboxID: "sbx-nenhuma", Session: "s", Mark: authorship.Mark{Agent: "A", Mode: authorship.Assisted}}); !errors.Is(err, cp.ErrNotFound) {
		u.Errorf("sandbox inexistente: %v", err)
	}
	want := map[cp.SessionGroup]int{{Agent: "A", Mode: "assisted"}: 2, {Agent: "B", Mode: "autonomous"}: 1}
	if r := u.read(cp.UsageQuery{}); !reflect.DeepEqual(r.Total.Sessions, want) || !reflect.DeepEqual(r.Teams["t1"].Sessions, want) {
		u.Errorf("sessões: %+v", r.Total.Sessions)
	}
	u.wait(3 * time.Hour)
	edges := []time.Time{time.Now().Add(-time.Hour), time.Now().Add(time.Hour)}
	if r := u.read(cp.UsageQuery{Edges: edges}); len(r.Total.Sessions) != 0 {
		u.Errorf("abertas antes do período: %+v", r.Total.Sessions)
	}
}

func testUsageOutage(u *usageTest) {
	u.on(cp.Sandbox{ID: "sbx-ligada", OwnerID: u.ana})
	u.on(cp.Sandbox{ID: "sbx-caiu", OwnerID: u.bia})
	u.wait(time.Hour)
	u.must(u.BeatUsage(ctx))
	u.wait(3 * time.Hour) // a plataforma ficou fora do ar
	last, err := u.StartUsage(ctx)
	u.must(err)
	if d := time.Since(last) - 3*time.Hour; d.Abs() > 5*time.Minute {
		u.Errorf("última batida: %v", last)
	}
	// Quem percebe que ela caiu termina o trecho na última batida.
	u.must(u.EndRun(ctx, "sbx-caiu", last))
	u.move("sbx-caiu", cp.StateRunning, cp.StateFailed)
	u.must(u.EndRun(ctx, "sbx-caiu", time.Now())) // sem trecho aberto, nada muda
	u.hours("ligada na queda", sum(u.read(cp.UsageQuery{OwnerID: u.ana}).Total), 4, 8, 16)
	u.hours("caiu junto", sum(u.read(cp.UsageQuery{OwnerID: u.bia}).Total), 1, 2, 4)
	// Um trecho nunca termina antes de começar.
	u.on(cp.Sandbox{ID: "sbx-nova", OwnerID: u.bia})
	u.must(u.EndRun(ctx, "sbx-nova", last))
	u.hours("começou depois da batida", sum(u.read(cp.UsageQuery{OwnerID: u.bia}).Total), 1, 2, 4)
	// Reparada: volta a contar.
	if last, err = u.StartUsage(ctx); err != nil || time.Since(last) > 5*time.Minute {
		u.Errorf("a partida também é uma batida: %v %v", last, err)
	}
	u.wait(time.Hour)
	u.hours("trecho aberto de novo", sum(u.read(cp.UsageQuery{OwnerID: u.bia}).Total), 2, 4, 8)
}

func testUsageUnknown(u *usageTest) {
	u.must(u.CreateSandbox(ctx, cp.Sandbox{ID: "sbx-1", OwnerID: u.ana, Blueprint: "linux", State: cp.StateRunning}, cp.Quota{}))
	u.wait(time.Hour)
	r := u.read(cp.UsageQuery{})
	u.hours("sem os recursos", sum(r.Total), 1, 0, 0)
	if !r.UnknownResources || u.read(cp.UsageQuery{OwnerID: u.bia}).UnknownResources {
		u.Error("a resposta precisa dizer que falta, só a quem falta")
	}
	u.must(u.SetSandboxResources(ctx, "sbx-1", 2, 4096))
	r = u.read(cp.UsageQuery{})
	u.hours("completado", sum(r.Total), 1, 2, 4)
	if r.UnknownResources {
		u.Error("já se sabe")
	}
}

func testUsagePurge(u *usageTest) {
	u.trigger("trg-1", u.ana, "")
	round := func(n int) {
		id := fmt.Sprintf("sbx-%d", n)
		u.on(cp.Sandbox{ID: id, OwnerID: u.ana})
		u.must(u.PutSessionMark(ctx, cp.SessionMark{SandboxID: id, Session: "s", Mark: authorship.Mark{Agent: "A", Mode: authorship.Assisted}}))
		u.must(u.CreateTask(ctx, cp.Task{ID: fmt.Sprintf("tsk-%d", n), TriggerID: "trg-1", OwnerID: u.ana, State: cp.TaskDone}))
		u.wait(time.Hour)
		u.off(id)
	}
	for n := range 3 {
		round(n)
	}
	u.on(cp.Sandbox{ID: "sbx-aberta", OwnerID: u.bia})
	u.wait(450 * 24 * time.Hour)
	round(9)
	before := time.Now().AddDate(0, 0, -400)
	left := func(what string, hours float64, n int) {
		u.Helper()
		r := u.read(cp.UsageQuery{OwnerID: u.ana})
		u.hours(what, sum(r.Total), hours, 2*hours, 4*hours)
		if s, k := r.Total.Sessions[cp.SessionGroup{Agent: "A", Mode: "assisted"}], r.Total.Tasks[cp.TaskDone]; s != n || k != n {
			u.Errorf("%s: %d sessões e %d tarefas, esperado %d", what, s, k, n)
		}
	}
	purge := func(want int) {
		u.Helper()
		n, err := u.PurgeExpired(ctx, cp.ExpiredUsage, before, 2, 0, func(int) cp.AuditEntry { return cp.AuditEntry{Action: "limpeza"} })
		if u.must(err); n != want {
			u.Errorf("saíram %d registros, esperado %d", n, want)
		}
	}
	if n, err := u.CountExpired(ctx, map[cp.ExpiredKind]time.Time{cp.ExpiredUsage: before}); err != nil || n[cp.ExpiredUsage] != 9 {
		u.Errorf("a contagem: %v %v", n, err)
	}
	purge(6)
	left("um lote", 2, 2)
	purge(3)
	purge(0)
	left("só o recente", 1, 1)
	if got := sum(u.read(cp.UsageQuery{OwnerID: u.bia}).Total).Seconds; got < 449*24*3600 {
		u.Errorf("o trecho aberto fica: %.0f s", got)
	}
}

func testUsageReach(u *usageTest) {
	u.team("t1", u.ana, u.bia)
	u.on(cp.Sandbox{ID: "sbx-1", OwnerID: u.ana, TeamID: "t1"})
	u.on(cp.Sandbox{ID: "sbx-2", OwnerID: u.ana})
	u.on(cp.Sandbox{ID: "sbx-3", OwnerID: u.bia, TeamID: "t1"})
	u.wait(time.Hour)
	u.hours("da Ana", sum(u.read(cp.UsageQuery{OwnerID: u.ana}).Total), 2, 4, 8)
	r := u.read(cp.UsageQuery{TeamID: "t1"})
	u.hours("do time", sum(r.Total), 2, 4, 8)
	if r.Total.ActivePeople != 2 || len(r.Teams) != 1 {
		u.Errorf("do time: %+v", r)
	}
	u.hours("de todos", sum(u.read(cp.UsageQuery{}).Total), 3, 6, 12)
}

// Uma mudança futura de estado ou de time que esqueça o gancho aparece aqui: em
// cada passo, só o que está ligado cresce, e no time de agora.
func testUsageOpenRunsMatch(u *usageTest) {
	u.team("t1", u.ana)
	u.trigger("trg-1", u.ana, "t1")
	u.on(cp.Sandbox{ID: "sbx-1", OwnerID: u.ana, TeamID: "t1"})
	check := func(step string) {
		u.Helper()
		want := map[string]float64{}
		list, err := u.ListSandboxes(ctx, cp.Everything)
		u.must(err)
		for _, sb := range list {
			if sb.State == cp.StateRunning {
				want[sb.TeamID] += 3600
			}
		}
		before := u.read(cp.UsageQuery{}).Teams
		u.wait(time.Hour)
		for team, now := range u.read(cp.UsageQuery{}).Teams {
			if grew := sum(now).Seconds - sum(before[team]).Seconds; math.Abs(grew-want[team]) > 300 {
				u.Errorf("%s, time %q: cresceu %.0f s, esperado %.0f", step, team, grew, want[team])
			}
		}
	}
	check("ligada")
	u.off("sbx-1")
	check("suspensa")
	u.must(u.ExpireSandbox(ctx, "sbx-1", func() cp.Expiry { sb, _ := u.GetSandbox(ctx, "sbx-1"); return cp.Expiry{SuspendedAt: sb.SuspendedAt} }()))
	check("apagando")
	u.on(cp.Sandbox{ID: "sbx-2", OwnerID: u.ana, TeamID: "t1"})
	check("outra")
	u.must(u.RemoveMember(ctx, "t1", u.ana))
	check("fora do time")
	u.must(u.DeleteSandbox(ctx, "sbx-2"))
	check("apagada")
}

func testUsageTaskRepair(u *usageTest) {
	u.trigger("trg-1", u.ana, "")
	u.on(cp.Sandbox{ID: "sbx-1", OwnerID: u.ana})
	for i, state := range []string{cp.TaskRunning, cp.TaskDone, cp.TaskWaiting, cp.TaskRunning} {
		t := cp.Task{ID: fmt.Sprintf("tsk-%d", i), TriggerID: "trg-1", OwnerID: u.ana, IssueIID: i + 1, State: state, SandboxID: "sbx-1"}
		if i == 3 {
			t.SandboxID = "sbx-sumiu"
		}
		u.must(u.CreateTask(ctx, t))
	}
	_, err := u.StartUsage(ctx)
	u.must(err)
	u.tasks("como a lista de tarefas mostra", map[string]int{cp.TaskRunning: 1, cp.TaskDone: 1, cp.TaskWaiting: 1, cp.TaskStopped: 1})
}

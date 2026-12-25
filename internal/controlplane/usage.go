package controlplane

import (
	"context"
	"time"
)

// Este arquivo diz o que é o uso da plataforma e como ele é guardado. A consulta
// está em usage_report.go, e o que acontece quando a plataforma cai, em
// usage_watch.go. Ver ADR 0024.

// UsageKind é de onde vem o tempo de uma sandbox ligada.
type UsageKind string

// Origens. A reserva espera uma tarefa, e ninguém a usa ainda.
const (
	UsageByPerson  UsageKind = "person"
	UsageByTask    UsageKind = "task"
	UsageByReserve UsageKind = "reserve"
)

// UsageRun é um trecho: a sandbox ligada, com o mesmo time, a mesma origem e os
// mesmos recursos. Cada sandbox tem no máximo um aberto.
type UsageRun struct {
	SandboxID, OwnerID, TeamID string
	Kind                       UsageKind
	// CPUs e MemoryMB são o que ela reserva; 0 é "não se sabe".
	CPUs, MemoryMB int
	StartedAt      time.Time
	EndedAt        *time.Time // nil: continua ligada
}

// RunOf é o trecho que a sandbox deveria ter aberto; false se ela não está ligada.
func RunOf(sb Sandbox) (UsageRun, bool) {
	kind := UsageByPerson
	switch {
	case sb.Reviewer():
		kind = UsageByTask
	case sb.Pool != "":
		kind = UsageByReserve
	case sb.OriginTask != "":
		kind = UsageByTask
	}
	cpus, memoryMB := sb.withWebEditor()
	return UsageRun{SandboxID: sb.ID, OwnerID: sb.OwnerID, TeamID: sb.TeamID, Kind: kind, CPUs: cpus, MemoryMB: memoryMB}, sb.State == StateRunning
}

// Amend corrige no trecho aberto o que só se soube depois de ele começar, e não
// é uma mudança: a tarefa que abriu a sandbox, ligada a ela depois de ela existir,
// e os recursos que faltavam.
func (r UsageRun) Amend(want UsageRun) UsageRun {
	if r.Kind == UsageByPerson && want.Kind == UsageByTask {
		r.Kind = want.Kind
	}
	if r.CPUs == 0 && r.MemoryMB == 0 {
		r.CPUs, r.MemoryMB = want.CPUs, want.MemoryMB
	}
	return r
}

// Same diz se os dois são o mesmo trecho, começado em qualquer hora.
func (r UsageRun) Same(o UsageRun) bool {
	r.StartedAt, r.EndedAt, o.StartedAt, o.EndedAt = time.Time{}, nil, time.Time{}, nil
	return r == o
}

// TaskEnded diz se a tarefa neste estado não muda mais sozinha.
func TaskEnded(state string) bool {
	return state == TaskDone || state == TaskFailed || state == TaskCanceled || state == TaskStopped
}

// UsageDeletedTeams é o time em que a consulta junta os que foram apagados.
const UsageDeletedTeams = "*"

// UsageQuery é o que se quer saber. Sem OwnerID nem TeamID, é de todos.
type UsageQuery struct {
	OwnerID string
	TeamID  string
	// Edges são o começo de cada dia e, por último, o fim do período.
	Edges []time.Time
}

// UsageTime é o tempo das sandboxes ligadas e o que elas reservaram nele. O que
// é por segundo é a soma da duração vezes o recurso.
type UsageTime struct {
	Seconds         float64
	CPUSeconds      float64
	MemoryMBSeconds float64
	// Unknown diz que parte do tempo não tem os recursos registrados: CPU e memória
	// estão incompletas.
	Unknown bool
}

// Add soma o tempo de o.
func (t *UsageTime) Add(o UsageTime) {
	t.Seconds += o.Seconds
	t.CPUSeconds += o.CPUSeconds
	t.MemoryMBSeconds += o.MemoryMBSeconds
	t.Unknown = t.Unknown || o.Unknown
}

// SessionGroup separa as sessões abertas por agente e modo.
type SessionGroup struct{ Agent, Mode string }

// UsageTally é o uso de um grupo: um time, os recursos pessoais ou tudo.
type UsageTally struct {
	// ActivePeople são as pessoas distintas que tiveram sandbox própria ligada ou
	// abriram uma sessão acompanhada.
	ActivePeople int
	Time         map[UsageKind]UsageTime
	Sessions     map[SessionGroup]int
	Tasks        map[string]int // por estado
}

// NewUsageTally cria um grupo vazio.
func NewUsageTally() *UsageTally {
	return &UsageTally{Time: map[UsageKind]UsageTime{}, Sessions: map[SessionGroup]int{}, Tasks: map[string]int{}}
}

// UsageReport é o que o banco sabe do período.
type UsageReport struct {
	// Since é desde quando se mede.
	Since time.Time
	// UnknownResources diz que há trecho sem os recursos: a soma deles está incompleta.
	UnknownResources bool
	Total            *UsageTally
	Days             []UsageTime // um por dia de Edges
	// Teams traz só quem teve uso; "" são os recursos pessoais, e UsageDeletedTeams,
	// os times que não existem mais.
	Teams map[string]*UsageTally
	// Names são os times que existem.
	Names map[string]string
}

// NewUsageReport cria a resposta vazia de um período com days dias.
func NewUsageReport(days int) UsageReport {
	return UsageReport{Total: NewUsageTally(), Days: make([]UsageTime, days), Teams: map[string]*UsageTally{}, Names: map[string]string{}}
}

// Team é o grupo do time, criado se faltar.
func (r *UsageReport) Team(id string) *UsageTally {
	if r.Teams[id] == nil {
		r.Teams[id] = NewUsageTally()
	}
	return r.Teams[id]
}

// AddTime soma o tempo de um time num dia (a partir de 0).
func (r *UsageReport) AddTime(team string, kind UsageKind, day int, t UsageTime) {
	for _, g := range []*UsageTally{r.Total, r.Team(team)} {
		sum := g.Time[kind]
		sum.Add(t)
		g.Time[kind] = sum
	}
	r.Days[day].Add(t)
}

// AddSessions soma sessões abertas num time.
func (r *UsageReport) AddSessions(team string, g SessionGroup, n int) {
	r.Total.Sessions[g] += n
	r.Team(team).Sessions[g] += n
}

// AddTasks soma tarefas de um time.
func (r *UsageReport) AddTasks(team, state string, n int) {
	r.Total.Tasks[state] += n
	r.Team(team).Tasks[state] += n
}

// UsageStore guarda o uso. Os trechos, as sessões e as tarefas são gravados pelos
// métodos que mudam a sandbox, a sessão e a tarefa, na mesma transação: aqui só
// está o que não vem de uma dessas mudanças.
type UsageStore interface {
	// SetSandboxResources guarda o que a sandbox reserva. Ligada, completa o trecho
	// aberto que não os tinha, ou começa outro se eles mudaram.
	SetSandboxResources(ctx context.Context, id string, cpus, memoryMB int) error
	// SetWebEditorResources guarda o que o editor no navegador da sandbox reserva, que se
	// soma ao dela.
	SetWebEditorResources(ctx context.Context, id string, cpus, memoryMB int) error
	// StartUsage repara o uso quando a plataforma sobe, sem nenhum editor, e devolve a última batida
	// da vez anterior. O trecho de quem não está mais ligada termina nela.
	StartUsage(ctx context.Context) (time.Time, error)
	// EndRun termina em at o trecho aberto da sandbox, se há um; nunca antes de ele
	// começar. Vale para a que caiu antes de a plataforma perceber.
	EndRun(ctx context.Context, sandboxID string, at time.Time) error
	// BeatUsage registra que a plataforma está no ar.
	BeatUsage(ctx context.Context) error
	Usage(ctx context.Context, q UsageQuery) (UsageReport, error)
	// TeamsTime soma o tempo de cada time entre from e to; "" são os recursos
	// pessoais. É o que Usage diz de cada um, sem contar mais nada.
	TeamsTime(ctx context.Context, from, to time.Time) (map[string]UsageTime, error)
	// SandboxTime soma todo o tempo guardado da sandbox, em qualquer time.
	SandboxTime(ctx context.Context, sandboxID string) (UsageTime, error)
}

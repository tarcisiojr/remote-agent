package controlplane

import (
	"cmp"
	"context"
	"fmt"
	"math"
	"slices"
	"strconv"
	"time"

	"remote-agents/internal/controlplane/authorship"
)

// Alcances de uma consulta de uso.
const (
	UsageMine         = "me"
	UsageTeam         = "team"
	UsageOrganization = "organization"
)

const (
	// UsageMaxDays é o maior período de uma consulta: um trimestre.
	UsageMaxDays = 92
	// usageDefaultDays é o período de quem não escolhe.
	usageDefaultDays = 30
	usageTimeout     = 5 * time.Second
)

// UsageRequest é o que se pede do uso. As datas são dias inteiros em TimeZone, os
// dois incluídos; vazias, os últimos 30 dias com hoje.
type UsageRequest struct {
	Scope    string
	TeamID   string
	From, To string // AAAA-MM-DD
	TimeZone string // IANA
}

// UsageParamError é a recusa de um campo de UsageRequest.
type UsageParamError struct{ Param, Message string }

func (e *UsageParamError) Error() string { return e.Message }

func (e *UsageParamError) Unwrap() error { return ErrInvalidInput }

// UsageView é o uso para quem pediu. Não leva pessoa, sandbox, sessão, repositório
// nem a hora de nada: só totais.
type UsageView struct {
	Scope    string `json:"scope"`
	From     string `json:"from"`
	To       string `json:"to"`
	TimeZone string `json:"timeZone"`
	// TeamName é o nome do time, no uso de um só.
	TeamName string `json:"teamName,omitempty"`
	// MeasuredSince é desde quando a plataforma mede; antes disso, tudo é zero.
	MeasuredSince time.Time `json:"measuredSince"`
	// UnknownResources diz que CPU e memória de parte do tempo não são conhecidas.
	UnknownResources bool `json:"unknownResources"`
	// Currency é a moeda dos custos. Sem preço, não há moeda nem custo.
	Currency string      `json:"currency,omitempty"`
	Totals   UsageTotals `json:"totals"`
	// Days é um por dia do período. Só no próprio uso e no da organização: num time
	// pequeno, o dia diz quando cada pessoa trabalhou. Não é uma barreira: quem vê o
	// time chega aos dias consultando um período por vez.
	Days []UsageDay `json:"days,omitempty"`
	// Teams traz os times com uso, do que mais reservou CPU ao que menos. Só no da
	// organização.
	Teams []UsageTeamTotals `json:"teams,omitempty"`
}

// UsageTotals são os números de um grupo. O tempo é em segundos.
type UsageTotals struct {
	// ActivePeople não vem no próprio uso. O da organização não é a soma dos times:
	// quem está em dois conta uma vez.
	ActivePeople *int  `json:"activePeople,omitempty"`
	RunSeconds   int64 `json:"runSeconds"`
	// CPUSeconds e MemoryMBSeconds são o tempo vezes o que a sandbox reservava.
	CPUSeconds      int64         `json:"cpuSeconds"`
	MemoryMBSeconds int64         `json:"memoryMbSeconds"`
	ByKind          UsageByKind   `json:"byKind"`
	Sessions        UsageSessions `json:"sessions"`
	Tasks           UsageTasks    `json:"tasks"`
	// Cost é o que foi reservado, pelo preço atual, em milionésimos da moeda.
	Cost *int64 `json:"cost,omitempty"`
}

// UsageByKind é o tempo de cada origem, em segundos.
type UsageByKind struct {
	Person  int64 `json:"person"`
	Task    int64 `json:"task"`
	Reserve int64 `json:"reserve"`
}

// UsageSessions são as sessões abertas.
type UsageSessions struct {
	Total      int          `json:"total"`
	Assisted   int          `json:"assisted"`
	Autonomous int          `json:"autonomous"`
	ByAgent    []UsageAgent `json:"byAgent"`
}

// UsageAgent são as sessões de um agente.
type UsageAgent struct {
	Agent string `json:"agent"`
	Count int    `json:"count"`
}

// UsageTasks são as tarefas criadas no período, como estão agora.
type UsageTasks struct {
	Total   int `json:"total"`
	Done    int `json:"done"`
	Failed  int `json:"failed"`
	Stopped int `json:"stopped"`
	// Canceled são as que saíram da fila sem começar.
	Canceled int `json:"canceled"`
	Active   int `json:"active"`
}

// UsageDay é o tempo de um dia.
type UsageDay struct {
	Date            string `json:"date"`
	RunSeconds      int64  `json:"runSeconds"`
	CPUSeconds      int64  `json:"cpuSeconds"`
	MemoryMBSeconds int64  `json:"memoryMbSeconds"`
	Cost            *int64 `json:"cost,omitempty"`
}

// Tipos de linha em UsageView.Teams.
const (
	UsageRowTeam     = "team"
	UsageRowPersonal = "personal"
	UsageRowDeleted  = "deleted"
)

// UsageTeamTotals é a linha de um time.
type UsageTeamTotals struct {
	TeamID string `json:"teamId,omitempty"`
	Name   string `json:"name,omitempty"`
	// Kind é team, personal (sem time) ou deleted (os que não existem mais, juntos).
	Kind string `json:"kind"`
	UsageTotals
}

// Usage responde o uso a quem pode vê-lo.
func (s *Service) Usage(ctx context.Context, user User, req UsageRequest) (UsageView, error) {
	query, view, err := s.usageQuery(user, req)
	if err != nil {
		return UsageView{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, usageTimeout)
	defer cancel()
	report, err := s.store.Usage(ctx, query)
	if err != nil {
		return UsageView{}, fmt.Errorf("somando o uso: %w", err)
	}
	if query.TeamID != "" && report.Names[query.TeamID] == "" {
		return UsageView{}, ErrNotFound
	}
	price, err := s.store.UsagePrice(ctx)
	if err != nil {
		return UsageView{}, fmt.Errorf("lendo o preço do uso: %w", err)
	}
	if price != nil {
		view.Currency = price.Currency
	}
	view.TeamName = report.Names[query.TeamID]
	view.MeasuredSince, view.UnknownResources, view.Totals = report.Since, report.UnknownResources, totalsOf(report.Total, price)
	if view.Scope == UsageMine {
		view.Totals.ActivePeople = nil
	}
	if view.Scope != UsageTeam {
		for i, d := range report.Days {
			date := query.Edges[i].Format(time.DateOnly)
			view.Days = append(view.Days, UsageDay{Date: date, RunSeconds: whole(d.Seconds), CPUSeconds: whole(d.CPUSeconds), MemoryMBSeconds: whole(d.MemoryMBSeconds), Cost: costOf(price, d)})
		}
	}
	if view.Scope == UsageOrganization {
		view.Teams = teamRows(report, price)
	}
	return view, nil
}

// ExportUsage é Usage para um arquivo. Levar o uso de outras pessoas para fora da
// plataforma fica na auditoria.
func (s *Service) ExportUsage(ctx context.Context, user User, req UsageRequest) (UsageView, error) {
	view, err := s.Usage(ctx, user, req)
	if err == nil && view.Scope != UsageMine {
		s.Audit(ctx, user, "usage.export", req.TeamID, fmt.Sprintf("alcance=%s de=%s até=%s", view.Scope, view.From, view.To))
	}
	return view, err
}

// usageQuery confere quem pede e o que pede. A permissão vem antes: quem não
// alcança o time não descobre nada pelas outras recusas.
func (s *Service) usageQuery(user User, req UsageRequest) (UsageQuery, UsageView, error) {
	var q UsageQuery
	view := UsageView{Scope: cmp.Or(req.Scope, UsageMine), TimeZone: cmp.Or(req.TimeZone, "UTC")}
	action, res := ViewOwnUsage, Resource{OwnerID: user.ID}
	switch view.Scope {
	case UsageMine:
		q.OwnerID = user.ID
	case UsageTeam:
		if req.TeamID == "" {
			return q, view, &UsageParamError{"teamId", "diga o time em teamId"}
		}
		q.TeamID, action, res = req.TeamID, ViewTeamUsage, Resource{TeamID: req.TeamID}
	case UsageOrganization:
		action, res = ReadUsage, OrgWide
	default:
		return q, view, &UsageParamError{"scope", "use me, team ou organization"}
	}
	if err := Authorize(user, action, res); err != nil {
		return q, view, err
	}
	if view.Scope != UsageTeam && req.TeamID != "" {
		return q, view, &UsageParamError{"teamId", "teamId só vale com scope=team"}
	}
	loc, err := loadZone(view.TimeZone)
	if err != nil {
		return q, view, &UsageParamError{"timeZone", "fuso horário desconhecido; use um nome como America/Sao_Paulo"}
	}
	now := s.now().In(loc)
	to := civil(now)
	if req.To != "" {
		if to, err = time.Parse(time.DateOnly, req.To); err != nil {
			return q, view, &UsageParamError{"to", "use a data como AAAA-MM-DD"}
		}
	}
	from := to.AddDate(0, 0, 1-usageDefaultDays)
	if req.From != "" {
		if from, err = time.Parse(time.DateOnly, req.From); err != nil {
			return q, view, &UsageParamError{"from", "use a data como AAAA-MM-DD"}
		}
	}
	if from.After(to) {
		return q, view, &UsageParamError{"from", "o começo do período vem depois do fim"}
	}
	if to.Sub(from) >= UsageMaxDays*24*time.Hour {
		return q, view, &UsageParamError{"from", "peça até " + strconv.Itoa(UsageMaxDays) + " dias por vez"}
	}
	view.From, view.To = from.Format(time.DateOnly), to.Format(time.DateOnly)
	for d := from; !d.After(to.AddDate(0, 0, 1)); d = d.AddDate(0, 0, 1) {
		q.Edges = append(q.Edges, dayStart(d, loc))
	}
	return q, view, nil
}

// civil é a data de t, sem fuso: contar dias nela não esbarra no horário de verão.
func civil(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
}

// dayStart é quando o dia começa em loc. Onde o relógio adianta à meia-noite, 0h
// não existe, e o dia começa à 1h.
func dayStart(day time.Time, loc *time.Location) time.Time {
	t := time.Date(day.Year(), day.Month(), day.Day(), 0, 0, 0, 0, loc)
	if t.Day() != day.Day() {
		return t.Add(time.Hour)
	}
	return t
}

func whole(v float64) int64 { return int64(math.Round(v)) }

// costOf é o custo de t; nil sem preço.
func costOf(price *Price, t UsageTime) *int64 {
	if price == nil {
		return nil
	}
	return new(price.Cost(t))
}

func totalsOf(g *UsageTally, price *Price) UsageTotals {
	out := UsageTotals{ActivePeople: &g.ActivePeople, Sessions: UsageSessions{ByAgent: []UsageAgent{}}}
	var sum UsageTime
	for _, t := range g.Time {
		sum.Add(t)
	}
	out.RunSeconds, out.CPUSeconds, out.MemoryMBSeconds = whole(sum.Seconds), whole(sum.CPUSeconds), whole(sum.MemoryMBSeconds)
	out.Cost = costOf(price, sum)
	out.ByKind = UsageByKind{
		Person: whole(g.Time[UsageByPerson].Seconds), Task: whole(g.Time[UsageByTask].Seconds), Reserve: whole(g.Time[UsageByReserve].Seconds),
	}
	agents := map[string]int{}
	for of, n := range g.Sessions {
		out.Sessions.Total += n
		agents[of.Agent] += n
		if of.Mode == string(authorship.Assisted) {
			out.Sessions.Assisted += n
		} else {
			out.Sessions.Autonomous += n
		}
	}
	for agent, n := range agents {
		out.Sessions.ByAgent = append(out.Sessions.ByAgent, UsageAgent{agent, n})
	}
	slices.SortFunc(out.Sessions.ByAgent, func(a, b UsageAgent) int {
		return cmp.Or(cmp.Compare(b.Count, a.Count), cmp.Compare(a.Agent, b.Agent))
	})
	for state, n := range g.Tasks {
		out.Tasks.Total += n
		switch state {
		case TaskDone:
			out.Tasks.Done += n
		case TaskFailed:
			out.Tasks.Failed += n
		case TaskStopped:
			out.Tasks.Stopped += n
		case TaskCanceled:
			out.Tasks.Canceled += n
		default:
			out.Tasks.Active += n
		}
	}
	return out
}

// teamRows põe os times por CPU reservada, e depois deles o que não é de um time.
func teamRows(r UsageReport, price *Price) []UsageTeamTotals {
	out := make([]UsageTeamTotals, 0, len(r.Teams))
	for id, g := range r.Teams {
		row := UsageTeamTotals{TeamID: id, Name: r.Names[id], Kind: UsageRowTeam, UsageTotals: totalsOf(g, price)}
		switch id {
		case "":
			row.Kind = UsageRowPersonal
		case UsageDeletedTeams:
			row.TeamID, row.Kind = "", UsageRowDeleted
		}
		out = append(out, row)
	}
	last := map[string]int{UsageRowTeam: 0, UsageRowPersonal: 1, UsageRowDeleted: 2}
	slices.SortFunc(out, func(a, b UsageTeamTotals) int {
		return cmp.Or(cmp.Compare(last[a.Kind], last[b.Kind]), cmp.Compare(b.CPUSeconds, a.CPUSeconds), cmp.Compare(a.Name, b.Name), cmp.Compare(a.TeamID, b.TeamID))
	})
	return out
}

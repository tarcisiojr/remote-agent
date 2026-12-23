package controlplane

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// Este arquivo dá preço ao que as sandboxes reservaram e guarda a verba mensal dos
// times. O custo não é o do modelo, que a plataforma não conhece, e o orçamento só
// avisa: os avisos estão em budget_watch.go. Ver ADR 0028.

const (
	// moneyUnit é quanto vale uma unidade da moeda: os valores são inteiros em
	// milionésimos, para guardar e comparar sem erro de arredondamento.
	moneyUnit = 1_000_000
	// maxMoney é o maior preço e a maior verba: um bilhão.
	maxMoney = 1_000_000_000 * moneyUnit
	// maxCost é onde o custo para de crescer: o maior inteiro que o JavaScript lê
	// sem perder precisão.
	maxCost     = 1<<53 - 1
	maxCurrency = 12
)

// Price é o preço do recurso reservado, um só para a organização. Vale também para
// o que já foi usado.
type Price struct {
	// Currency é texto livre, como aparece nas telas: BRL, créditos.
	Currency string `json:"currency"`
	// CPUHour e GBHour são o preço de uma hora de vCPU e de GB, em milionésimos.
	CPUHour int64 `json:"cpuHour"`
	GBHour  int64 `json:"gbHour"`
	// TimeZone é o fuso em que o mês começa.
	TimeZone string `json:"timeZone"`
}

// Cost é o custo do tempo t, em milionésimos da moeda.
func (p Price) Cost(t UsageTime) int64 {
	cost := (t.CPUSeconds*float64(p.CPUHour) + t.MemoryMBSeconds/1024*float64(p.GBHour)) / 3600
	if cost >= maxCost {
		return maxCost
	}
	return whole(cost)
}

// Repriced diz se trocar old por next muda o que o uso custa ou em que moeda. Só o
// fuso não muda.
func Repriced(old, next *Price) bool {
	if old == nil || next == nil {
		return old != next
	}
	return old.Currency != next.Currency || old.CPUHour != next.CPUHour || old.GBHour != next.GBHour
}

func (p Price) check() error {
	switch {
	case p.Currency == "" || utf8.RuneCountInString(p.Currency) > maxCurrency || strings.ContainsFunc(p.Currency, func(r rune) bool { return r < ' ' || HiddenRune(r) }):
		return fmt.Errorf("%w: dê à moeda um nome de até %d caracteres", ErrInvalidInput, maxCurrency)
	case p.CPUHour < 0 || p.CPUHour > maxMoney || p.GBHour < 0 || p.GBHour > maxMoney:
		return fmt.Errorf("%w: cada preço vai de zero a um bilhão", ErrInvalidInput)
	case p.CPUHour == 0 && p.GBHour == 0:
		return fmt.Errorf("%w: dê um preço à vCPU·h ou ao GB·h; para não ter custo, remova o preço", ErrInvalidInput)
	}
	_, err := loadZone(p.TimeZone)
	return err
}

// loadZone acha o fuso pelo nome. "Local" e o vazio seriam o do servidor, que quem
// pede não conhece.
func loadZone(name string) (*time.Location, error) {
	loc, err := time.LoadLocation(name)
	if err != nil || name == "" || name == "Local" {
		return nil, fmt.Errorf("%w: fuso horário desconhecido; use um nome como America/Sao_Paulo", ErrInvalidInput)
	}
	return loc, nil
}

func (p Price) String() string {
	return fmt.Sprintf("%s por vCPU·h e %s por GB·h em %s, fuso %s", money(p.CPUHour), money(p.GBHour), p.Currency, p.TimeZone)
}

// month é o mês de now no fuso do preço: a data do dia 1, e quando ele começa e
// termina.
func (p Price) month(now time.Time) (first, from, to time.Time, err error) {
	loc, err := loadZone(p.TimeZone)
	if err != nil {
		return first, from, to, err
	}
	day := civil(now.In(loc))
	first = day.AddDate(0, 0, 1-day.Day())
	return first, dayStart(first, loc), dayStart(first.AddDate(0, 1, 0), loc), nil
}

// money escreve o valor como nas telas, sem a moeda: 1.004,50. Menos que um centavo
// aparece inteiro.
func money(v int64) string {
	digits := strconv.FormatInt(v/moneyUnit, 10)
	for i := len(digits) - 3; i > 0; i -= 3 {
		digits = digits[:i] + "." + digits[i:]
	}
	cents := fmt.Sprintf("%06d", v%moneyUnit)
	short := strings.TrimRight(cents, "0")
	switch {
	case short == "":
		return digits
	case len(short) == 1:
		short += "0"
	}
	return digits + "," + short
}

// TeamBudget é a verba mensal de um time, em milionésimos da moeda.
type TeamBudget struct {
	TeamID string
	Amount int64
}

// BudgetStore guarda o preço e a verba dos times.
type BudgetStore interface {
	// UsagePrice devolve nil sem preço, e SetUsagePrice com nil o remove. Os
	// orçamentos ficam; se o preço muda (Repriced), os avisos do mês de todos os
	// times podem se repetir: um valor digitado errado não cala o mês.
	UsagePrice(ctx context.Context) (*Price, error)
	SetUsagePrice(ctx context.Context, p *Price) error
	TeamBudgets(ctx context.Context) ([]TeamBudget, error)
	// SetTeamBudget troca a verba, e com ela os avisos do mês podem se repetir; 0 a
	// remove. Devolve ErrNotFound se o time não existe.
	SetTeamBudget(ctx context.Context, b TeamBudget) error
	// MarkBudget registra que o nível foi avisado no mês que começa em month. Só
	// devolve true a quem registrou: false se este nível ou um maior já foi avisado,
	// ou se a verba não é mais b.Amount ou o preço não é mais p: o gasto comparado já
	// não vale.
	MarkBudget(ctx context.Context, b TeamBudget, p Price, month time.Time, level int) (bool, error)
}

// MonthBudget é o mês de um time. Sem preço, não há Currency nem Spent; sem
// orçamento, não há Amount.
type MonthBudget struct {
	TeamID   string `json:"teamId"`
	TeamName string `json:"teamName"`
	// Month é o mês corrente no fuso do preço: AAAA-MM.
	Month    string `json:"month,omitempty"`
	Currency string `json:"currency,omitempty"`
	// Amount é a verba, e Spent, o gasto até agora, em milionésimos da moeda.
	Amount *int64 `json:"amount,omitempty"`
	Spent  *int64 `json:"spent,omitempty"`
	// UnknownResources diz que parte do tempo não tem os recursos registrados: o
	// gasto real é maior.
	UnknownResources bool `json:"unknownResources,omitempty"`
}

// Budgets são o preço e o mês de todos os times.
type Budgets struct {
	Price *Price        `json:"price,omitempty"`
	Teams []MonthBudget `json:"teams"`
}

// Budgets mostra o preço e o orçamento de cada time a quem vê o uso da organização.
func (s *Service) Budgets(ctx context.Context, user User) (Budgets, error) {
	if err := Authorize(user, ReadUsage, OrgWide); err != nil {
		return Budgets{}, err
	}
	teams, err := s.store.ListTeams(ctx)
	if err != nil {
		return Budgets{}, err
	}
	return s.monthBudgets(ctx, teams)
}

// TeamBudget mostra o orçamento de um time a quem vê o uso dele.
func (s *Service) TeamBudget(ctx context.Context, user User, teamID string) (MonthBudget, error) {
	if err := Authorize(user, ViewTeamUsage, Resource{TeamID: teamID}); err != nil {
		return MonthBudget{}, err
	}
	team, err := s.store.GetTeam(ctx, teamID)
	if err != nil {
		return MonthBudget{}, err
	}
	all, err := s.monthBudgets(ctx, []Team{team})
	if err != nil {
		return MonthBudget{}, err
	}
	return all.Teams[0], nil
}

func (s *Service) monthBudgets(ctx context.Context, teams []Team) (Budgets, error) {
	out := Budgets{Teams: make([]MonthBudget, 0, len(teams))}
	price, err := s.store.UsagePrice(ctx)
	if err != nil {
		return out, err
	}
	budgets, err := s.store.TeamBudgets(ctx)
	if err != nil {
		return out, err
	}
	var month string
	var spent map[string]UsageTime
	if price != nil {
		first, from, to, err := price.month(s.now())
		if err != nil {
			return out, err
		}
		month = first.Format("2006-01")
		if spent, err = s.teamsTime(ctx, from, to); err != nil {
			return out, err
		}
	}
	out.Price = price
	for _, t := range teams {
		row := MonthBudget{TeamID: t.ID, TeamName: t.Name, Month: month}
		if i := slices.IndexFunc(budgets, func(b TeamBudget) bool { return b.TeamID == t.ID }); i >= 0 {
			row.Amount = &budgets[i].Amount
		}
		if price != nil {
			used := spent[t.ID]
			row.Currency, row.Spent, row.UnknownResources = price.Currency, new(price.Cost(used)), used.Unknown
		}
		out.Teams = append(out.Teams, row)
	}
	return out, nil
}

func (s *Service) teamsTime(ctx context.Context, from, to time.Time) (map[string]UsageTime, error) {
	ctx, cancel := context.WithTimeout(ctx, usageTimeout)
	defer cancel()
	out, err := s.store.TeamsTime(ctx, from, to)
	if err != nil {
		return nil, fmt.Errorf("somando o gasto dos times: %w", err)
	}
	return out, nil
}

// CurrencyChangeError é a recusa de trocar a moeda sem confirmar: a verba dos times
// não é convertida.
type CurrencyChangeError struct {
	// Teams é quantos times têm orçamento, e From, a moeda de antes; vazia, o preço
	// tinha sido removido.
	Teams    int
	From, To string
}

func (e *CurrencyChangeError) Error() string {
	who, have := "1 time tem", "1 time"
	if e.Teams != 1 {
		who, have = fmt.Sprintf("%d times têm", e.Teams), fmt.Sprintf("%d times", e.Teams)
	}
	if e.From == "" {
		return fmt.Sprintf("os orçamentos guardados de %s passam a valer em %s, com os mesmos números; confirme a troca", have, e.To)
	}
	return fmt.Sprintf("%s orçamento em %s; os valores ficam iguais e passam a valer em %s; confirme a troca", who, e.From, e.To)
}

func (e *CurrencyChangeError) Unwrap() error { return ErrConflict }

// SetPrice troca o preço da organização. confirmCurrency aceita que a verba dos
// times passe a valer na moeda nova.
func (s *Service) SetPrice(ctx context.Context, user User, p Price, confirmCurrency bool) error {
	if err := Authorize(user, ManageBudgets, OrgWide); err != nil {
		return err
	}
	p.Currency = strings.TrimSpace(p.Currency)
	if err := p.check(); err != nil {
		return err
	}
	old, err := s.store.UsagePrice(ctx)
	if err != nil {
		return err
	}
	before, from := "nenhum", ""
	if old != nil {
		before, from = old.String(), old.Currency
	}
	if from != p.Currency && !confirmCurrency {
		budgets, err := s.store.TeamBudgets(ctx)
		if err != nil {
			return err
		}
		if len(budgets) > 0 {
			return &CurrencyChangeError{Teams: len(budgets), From: from, To: p.Currency}
		}
	}
	if err := s.store.SetUsagePrice(ctx, &p); err != nil {
		return err
	}
	s.Audit(ctx, user, "budget.price", "", "de "+before+" para "+p.String())
	return nil
}

// DeletePrice remove o preço: o custo some e os avisos param. Os orçamentos ficam
// guardados.
func (s *Service) DeletePrice(ctx context.Context, user User) error {
	if err := Authorize(user, ManageBudgets, OrgWide); err != nil {
		return err
	}
	old, err := s.store.UsagePrice(ctx)
	if err != nil || old == nil {
		return err
	}
	if err := s.store.SetUsagePrice(ctx, nil); err != nil {
		return err
	}
	s.Audit(ctx, user, "budget.price", "", "de "+old.String()+" para nenhum")
	return nil
}

// SetTeamBudget troca a verba mensal do time.
func (s *Service) SetTeamBudget(ctx context.Context, user User, teamID string, amount int64) error {
	return s.changeTeamBudget(ctx, user, teamID, func(price *Price) (int64, error) {
		switch {
		case price == nil:
			return 0, fmt.Errorf("%w: defina antes o preço da vCPU·h e do GB·h", ErrInvalidInput)
		case amount < 1 || amount > maxMoney:
			return 0, fmt.Errorf("%w: o orçamento é maior que zero e vai até um bilhão", ErrInvalidInput)
		}
		return amount, nil
	})
}

// DeleteTeamBudget deixa o time sem orçamento.
func (s *Service) DeleteTeamBudget(ctx context.Context, user User, teamID string) error {
	return s.changeTeamBudget(ctx, user, teamID, func(*Price) (int64, error) { return 0, nil })
}

func (s *Service) changeTeamBudget(ctx context.Context, user User, teamID string, next func(*Price) (int64, error)) error {
	if err := Authorize(user, ManageBudgets, Resource{TeamID: teamID}); err != nil {
		return err
	}
	team, err := s.store.GetTeam(ctx, teamID)
	if err != nil {
		return err
	}
	price, err := s.store.UsagePrice(ctx)
	if err != nil {
		return err
	}
	amount, err := next(price)
	if err != nil {
		return err
	}
	budgets, err := s.store.TeamBudgets(ctx)
	if err != nil {
		return err
	}
	var old int64
	if i := slices.IndexFunc(budgets, func(b TeamBudget) bool { return b.TeamID == teamID }); i >= 0 {
		old = budgets[i].Amount
	}
	if old == amount {
		return nil
	}
	if err := s.store.SetTeamBudget(ctx, TeamBudget{TeamID: teamID, Amount: amount}); err != nil {
		return err
	}
	show := func(v int64) string {
		switch {
		case v == 0:
			return "nenhum"
		case price == nil:
			return money(v)
		}
		return money(v) + " " + price.Currency
	}
	s.Audit(ctx, user, "budget.team", teamID, team.Name+": de "+show(old)+" para "+show(amount))
	return nil
}

// SandboxCost é o custo de uma sandbox até agora. Sem preço, vem vazio.
type SandboxCost struct {
	// Cost é em milionésimos da moeda.
	Cost     *int64 `json:"cost,omitempty"`
	Currency string `json:"currency,omitempty"`
	// KeptDays vem quando a sandbox é mais antiga que o uso guardado: o custo é só
	// o dos últimos KeptDays dias.
	KeptDays int `json:"keptDays,omitempty"`
	// UnknownResources diz que parte do tempo não tem os recursos registrados: o
	// custo real é maior.
	UnknownResources bool `json:"unknownResources,omitempty"`
}

// SandboxCost diz ao dono quanto a sandbox custou.
func (s *Service) SandboxCost(ctx context.Context, user User, id string) (SandboxCost, error) {
	sb, err := s.store.GetSandbox(ctx, id)
	if err != nil {
		return SandboxCost{}, err
	}
	if err := Authorize(user, ViewSandboxCost, sb.Resource()); err != nil {
		return SandboxCost{}, err
	}
	price, err := s.store.UsagePrice(ctx)
	if err != nil || price == nil {
		return SandboxCost{}, err
	}
	t, err := s.store.SandboxTime(ctx, id)
	if err != nil {
		return SandboxCost{}, fmt.Errorf("somando o custo da sandbox: %w", err)
	}
	out := SandboxCost{Cost: new(price.Cost(t)), Currency: price.Currency, UnknownResources: t.Unknown}
	if sb.CreatedAt.Before(s.now().AddDate(0, 0, -usageKeepDays)) {
		out.KeptDays = usageKeepDays
	}
	return out, nil
}

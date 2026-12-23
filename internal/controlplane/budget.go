package controlplane

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// Este arquivo dá preço ao que as sandboxes reservaram e guarda a verba mensal dos
// times. O custo não é o do modelo, que a plataforma não conhece. O orçamento avisa
// (budget_watch.go) e, se a organização quiser, impede o que é novo (teamroom.go). Ver
// ADR 0028.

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
	// maxTeamRunning é a maior quota de ligadas de um time.
	maxTeamRunning = 10_000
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

// TeamBudget é o que a organização dá a um time; 0 é não ter.
type TeamBudget struct {
	TeamID string
	// Amount é a verba mensal, em milionésimos da moeda.
	Amount int64
	// Block impede o que é novo quando a verba do mês acaba. Só existe com uma verba.
	Block bool
	// Running é quantas sandboxes o time pode ter ligadas ao mesmo tempo.
	Running int
}

// BudgetStore guarda o preço e a verba dos times.
type BudgetStore interface {
	// UsagePrice devolve nil sem preço, e SetUsagePrice com nil o remove. Os
	// orçamentos ficam; se o preço muda (Repriced), os avisos do mês de todos os
	// times podem se repetir: um valor digitado errado não cala o mês.
	UsagePrice(ctx context.Context) (*Price, error)
	SetUsagePrice(ctx context.Context, p *Price) error
	TeamBudgets(ctx context.Context) ([]TeamBudget, error)
	// SetTeamBudget aplica a mudança ao que o time tem, com ele travado, e devolve o de
	// antes e o de depois: duas mudanças ao mesmo tempo não se perdem. Se a verba muda,
	// os avisos do mês podem se repetir; se ela passa a impedir, só o de quem a atingiu.
	// Devolve ErrNotFound se o time não existe.
	SetTeamBudget(ctx context.Context, teamID string, c TeamBudgetChange) (before, after TeamBudget, err error)
	// MarkBudget registra que o nível foi avisado no mês que começa em month. Só
	// devolve true a quem registrou: false se este nível ou um maior já foi avisado,
	// ou se a verba não é mais b.Amount ou o preço não é mais p: o gasto comparado já
	// não vale. O mesmo se b.Block mudou: o aviso diria o efeito errado.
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
	// Block impede novas sandboxes ao atingir a verba.
	Block bool `json:"block,omitempty"`
	// Running é o limite de sandboxes ligadas ao mesmo tempo no time; ausente, não há
	// um. On são as que contam nele agora.
	Running int `json:"running,omitempty"`
	On      int `json:"on"`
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
	reach := Reach{}
	for _, t := range teams {
		reach.TeamIDs = append(reach.TeamIDs, t.ID)
	}
	sandboxes, err := s.store.ListSandboxes(ctx, reach)
	if err != nil {
		return out, err
	}
	byTeam := map[string][]Sandbox{}
	for _, sb := range sandboxes {
		byTeam[sb.TeamID] = append(byTeam[sb.TeamID], sb)
	}
	for _, t := range teams {
		row := MonthBudget{TeamID: t.ID, TeamName: t.Name, Month: month, On: countOn(byTeam[t.ID])}
		if i := slices.IndexFunc(budgets, func(b TeamBudget) bool { return b.TeamID == t.ID }); i >= 0 {
			b := budgets[i]
			row.Block, row.Running = b.Block, b.Running
			if b.Amount > 0 {
				row.Amount = &b.Amount
			}
		}
		if price != nil {
			used := spent[t.ID]
			row.Currency, row.Spent, row.UnknownResources = price.Currency, new(price.Cost(used)), used.Unknown
		}
		out.Teams = append(out.Teams, row)
	}
	return out, nil
}

// teamSum é uma soma do gasto dos times em andamento.
type teamSum struct {
	from, to time.Time
	done     chan struct{}
	out      map[string]UsageTime
	err      error
}

// teamsTime soma o gasto de todos os times. É uma consulta cara, e muitos webhooks chegam
// juntos: quem chega durante uma soma do mesmo período espera o resultado dela, que não deve
// ser mudado.
func (s *Service) teamsTime(ctx context.Context, from, to time.Time) (map[string]UsageTime, error) {
	s.sumMu.Lock()
	sum := s.sum
	if sum == nil || !sum.from.Equal(from) || !sum.to.Equal(to) {
		sum = &teamSum{from: from, to: to, done: make(chan struct{}), err: errors.New("a soma do gasto não terminou")}
		s.sum = sum
		s.sumMu.Unlock()
		s.runSum(ctx, sum)
		return sum.out, sum.err
	}
	s.sumMu.Unlock()
	select {
	case <-sum.done:
		return sum.out, sum.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// runSum faz a soma. Outros podem esperar por ela: quem a pediu desistir não a interrompe.
func (s *Service) runSum(ctx context.Context, sum *teamSum) {
	defer func() {
		s.sumMu.Lock()
		if s.sum == sum {
			s.sum = nil
		}
		s.sumMu.Unlock()
		close(sum.done)
	}()
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), usageTimeout)
	defer cancel()
	out, err := s.store.TeamsTime(ctx, sum.from, sum.to)
	if err != nil {
		err = fmt.Errorf("somando o gasto dos times: %w", err)
	}
	sum.out, sum.err = out, err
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
		if n := len(withAmount(budgets)); n > 0 {
			return &CurrencyChangeError{Teams: n, From: from, To: p.Currency}
		}
	}
	if err := s.store.SetUsagePrice(ctx, &p); err != nil {
		return err
	}
	s.Audit(ctx, user, "budget.price", "", "de "+before+" para "+p.String())
	return nil
}

// withAmount são os que têm uma verba.
func withAmount(budgets []TeamBudget) []TeamBudget {
	return slices.DeleteFunc(slices.Clone(budgets), func(b TeamBudget) bool { return b.Amount == 0 })
}

// DeletePrice remove o preço: o custo some, os avisos param e nenhum orçamento impede
// nada. Os orçamentos ficam guardados.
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

// TeamBudgetChange é o que mudar no que o time tem; nil fica como está.
type TeamBudgetChange struct {
	Amount *int64
	Block  *bool
	// Running 0 deixa o time sem quota.
	Running *int
}

// Apply é b com a mudança. Os stores a chamam com o time travado.
func (c TeamBudgetChange) Apply(b TeamBudget) (TeamBudget, error) {
	if c.Amount != nil {
		b.Amount = *c.Amount
	}
	if c.Block != nil {
		b.Block = *c.Block
	}
	if c.Running != nil {
		b.Running = *c.Running
	}
	if b.Block && b.Amount == 0 {
		return b, fmt.Errorf("%w: para impedir novas sandboxes, dê antes um orçamento ao time", ErrInvalidInput)
	}
	return b, nil
}

// SetTeamBudget troca a verba mensal do time, se ela impede e a quota de ligadas. Uma
// quota menor que as ligadas não desliga nenhuma.
func (s *Service) SetTeamBudget(ctx context.Context, user User, teamID string, c TeamBudgetChange) error {
	return s.changeTeamBudget(ctx, user, teamID, c, func(price *Price) error {
		switch {
		case c.Amount != nil && price == nil:
			return fmt.Errorf("%w: defina antes o preço da vCPU·h e do GB·h", ErrInvalidInput)
		case c.Amount != nil && (*c.Amount < 1 || *c.Amount > maxMoney):
			return fmt.Errorf("%w: o orçamento é maior que zero e vai até um bilhão", ErrInvalidInput)
		case c.Running != nil && (*c.Running < 0 || *c.Running > maxTeamRunning):
			return fmt.Errorf("%w: o limite de ligadas do time vai de 1 a 10.000; 0 o remove", ErrInvalidInput)
		}
		return nil
	})
}

// DeleteTeamBudget deixa o time sem orçamento e, com isso, sem impedir nada. A quota de
// ligadas fica.
func (s *Service) DeleteTeamBudget(ctx context.Context, user User, teamID string) error {
	none := TeamBudgetChange{Amount: new(int64), Block: new(bool)}
	return s.changeTeamBudget(ctx, user, teamID, none, func(*Price) error { return nil })
}

func (s *Service) changeTeamBudget(ctx context.Context, user User, teamID string, c TeamBudgetChange, check func(*Price) error) error {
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
	if err := check(price); err != nil {
		return err
	}
	before, after, err := s.store.SetTeamBudget(ctx, teamID, c)
	if err != nil || before == after {
		return err
	}
	s.Audit(ctx, user, "budget.team", teamID, team.Name+": de "+before.describe(price)+" para "+after.describe(price))
	return nil
}

func (b TeamBudget) describe(price *Price) string {
	out := "nenhum"
	if b.Amount > 0 {
		out = money(b.Amount)
		if price != nil {
			out += " " + price.Currency
		}
	}
	if b.Block {
		out += ", impedindo novas"
	}
	if b.Running > 0 {
		out += ", até " + OnCount(b.Running)
	}
	return out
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
	kept, err := s.retention(ctx)
	if err != nil {
		return SandboxCost{}, err
	}
	out := SandboxCost{Cost: new(price.Cost(t)), Currency: price.Currency, UnknownResources: t.Unknown}
	if sb.CreatedAt.Before(kept.before(ExpiredUsage, s.now())) {
		out.KeptDays = kept.UsageDays
	}
	return out, nil
}

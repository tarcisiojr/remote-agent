package controlplane

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// Este arquivo decide se um time pode ligar mais uma sandbox: a quota de ligadas ao
// mesmo tempo e, se a organização quiser, a verba do mês. As duas valem só para o que é
// novo: nada do que está ligado é desligado. Ver ADR 0033.

// TeamRunningLimitError é a recusa de ligar além da quota do time. É um ErrConflict.
type TeamRunningLimitError struct {
	TeamName string
	Limit    int
	// Sandboxes são as ligadas do time que quem pediu pode suspender.
	Sandboxes []OnSandbox
}

func (e *TeamRunningLimitError) Error() string {
	return fmt.Sprintf("o time %s está no limite de %s ao mesmo tempo; suspenda uma sua que esteja nele, espere uma vaga ou fale com a administração", e.TeamName, OnCount(e.Limit))
}

func (e *TeamRunningLimitError) Unwrap() error { return ErrConflict }

// TeamBudgetError é a recusa do que é novo num time que atingiu a verba do mês e
// impede. É um ErrConflict.
type TeamBudgetError struct {
	TeamName string
	// Month é o dia 1 do mês da verba, e Returns, o do mês em que o time volta a ter uma.
	Month, Returns time.Time
}

func (e *TeamBudgetError) Error() string {
	return fmt.Sprintf("o time %s atingiu o orçamento de %s; volta em %s, ou quando a administração aumentar o valor", e.TeamName, e.MonthText(), e.ReturnsText())
}

// MonthText é o mês da verba por extenso.
func (e *TeamBudgetError) MonthText() string { return monthOf(e.Month) }

// ReturnsText é o dia em que o time volta a ter verba, por extenso.
func (e *TeamBudgetError) ReturnsText() string { return "1º de " + monthOf(e.Returns) }

func (e *TeamBudgetError) Unwrap() error { return ErrConflict }

// NoRoom diz se err é a falta de lugar para mais uma sandbox, que passa: o limite da
// pessoa, a quota do time ou a verba dele.
func NoRoom(err error) bool {
	var owned *SandboxLimitError
	var running *RunningLimitError
	var team *TeamRunningLimitError
	var budget *TeamBudgetError
	return errors.As(err, &owned) || errors.As(err, &running) || errors.As(err, &team) || errors.As(err, &budget)
}

// WaitReason é o motivo, nos eventos, de uma tarefa esperar por err, e o time que a
// segura; sem um, é o limite da pessoa.
func WaitReason(err error) (reason, team string) {
	var full *TeamRunningLimitError
	var budget *TeamBudgetError
	switch {
	case errors.As(err, &full):
		return ReasonTeamLimit, full.TeamName
	case errors.As(err, &budget):
		return ReasonTeamBudget, budget.TeamName
	}
	return ReasonLimit, ""
}

// CheckTeam é Check para a quota do time, com on sandboxes ligadas nele e mais warm
// reservas. Os stores a chamam com a quota do time travada.
func (q Quota) CheckTeam(teamName string, limit, on, warm int) error {
	if q.Reserve {
		on += warm + 1
	}
	if on >= limit+q.Extra {
		return &TeamRunningLimitError{TeamName: teamName, Limit: limit}
	}
	return nil
}

// teamBudget é a verba e a quota do time; o valor zero, se ele não tem nenhuma.
func (s *Service) teamBudget(ctx context.Context, teamID string) (TeamBudget, error) {
	none := TeamBudget{TeamID: teamID}
	if teamID == "" {
		return none, nil
	}
	all, err := s.store.TeamBudgets(ctx)
	if err != nil {
		return none, err
	}
	for _, b := range all {
		if b.TeamID == teamID {
			return b, nil
		}
	}
	return none, nil
}

// CheckTeamBudget devolve TeamBudgetError se o time impede o que é novo e já atingiu a
// verba do mês. Não há trava: o gasto cresce sozinho enquanto algo está ligado. Uma
// conta que falha deixa passar, porque não pode parar o trabalho.
func (s *Service) CheckTeamBudget(ctx context.Context, teamID string) error {
	return s.checkTeamBudget(ctx, teamID, false)
}

// checkTeamBudget é CheckTeamBudget; com sure, a conta que falha é um erro.
func (s *Service) checkTeamBudget(ctx context.Context, teamID string, sure bool) error {
	reached, err := s.budgetReached(ctx, teamID)
	switch {
	case err != nil && sure:
		return fmt.Errorf("conferindo o orçamento do time: %w", err)
	case err != nil:
		s.log.WarnContext(ctx, "não foi possível conferir o orçamento do time; seguindo sem impedir", "time", teamID, "erro", err)
		return nil
	case reached == nil:
		return nil // um *TeamBudgetError nulo não é um erro nulo
	}
	return reached
}

// BudgetBlocked conta algo que a automação deixou de fazer por falta de verba.
func (s *Service) BudgetBlocked() { s.meter.Decision(DecisionBudgetBlock) }

func (s *Service) budgetReached(ctx context.Context, teamID string) (*TeamBudgetError, error) {
	b, err := s.teamBudget(ctx, teamID)
	if err != nil || !b.Block {
		return nil, err
	}
	price, err := s.store.UsagePrice(ctx)
	if err != nil || price == nil {
		return nil, err
	}
	first, from, to, err := price.month(s.now())
	if err != nil {
		return nil, err
	}
	spent, err := s.teamsTime(ctx, from, to)
	if err != nil || price.Cost(spent[teamID]) < b.Amount {
		return nil, err
	}
	team, err := s.store.GetTeam(ctx, teamID)
	if err != nil {
		return nil, err
	}
	return &TeamBudgetError{TeamName: team.Name, Month: first, Returns: first.AddDate(0, 1, 0)}, nil
}

// Room diz se cabe agora mais uma sandbox ligada da pessoa no time, que pode ser vazio:
// nil, ou a recusa que ela teria. Quem decide é o banco, ao ligar: isto só evita a
// tentativa que não daria certo. Se a conta da verba falha, ela não impede, a não ser
// com sure: quem já esperava por ela só sai da fila sabendo que há.
func (s *Service) Room(ctx context.Context, ownerID, teamID string, sure bool) error {
	if err := s.checkTeamBudget(ctx, teamID, sure); err != nil {
		return err
	}
	limits, err := s.Limits(ctx)
	if err != nil {
		return err
	}
	if limits.RunningPerUser > 0 {
		list, err := s.store.ListSandboxes(ctx, OwnedBy(ownerID))
		if err != nil {
			return err
		}
		if countOn(list) >= limits.RunningPerUser {
			return &RunningLimitError{Limit: limits.RunningPerUser}
		}
	}
	b, err := s.teamBudget(ctx, teamID)
	if err != nil || b.Running == 0 {
		return err
	}
	list, err := s.store.ListSandboxes(ctx, sharedWith(teamID))
	if err != nil || countOn(list) < b.Running {
		return err
	}
	team, err := s.store.GetTeam(ctx, teamID)
	if err != nil {
		return err
	}
	return &TeamRunningLimitError{TeamName: team.Name, Limit: b.Running}
}

func sharedWith(teamID string) Reach { return Reach{TeamIDs: []string{teamID}} }

// countOn conta as ligadas que ocupam vaga: as reservas cedem.
func countOn(list []Sandbox) int {
	n := 0
	for _, sb := range list {
		if sb.State.On() && sb.Pool == "" {
			n++
		}
	}
	return n
}

// YieldTeamReserves é YieldReserves para a quota do time, com as reservas de todos nele.
func (s *Service) YieldTeamReserves(ctx context.Context, teamID string) error {
	b, err := s.teamBudget(ctx, teamID)
	if err != nil || b.Running == 0 {
		return err
	}
	list, err := s.store.ListSandboxes(ctx, sharedWith(teamID))
	if err != nil {
		return err
	}
	return s.yieldOver(ctx, list, b.Running)
}

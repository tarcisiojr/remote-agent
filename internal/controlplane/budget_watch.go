package controlplane

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"remote-agents/internal/controlplane/notify"
)

// NearBudget é a parte da verba, em %, que avisa que ela está acabando.
const NearBudget = 80

// budgetLevels são as partes da verba, em %, que viram aviso, da maior para a menor:
// uma para agir, outra para saber.
var budgetLevels = []int{100, NearBudget}

// budgetLevel é o maior nível que o gasto atingiu; 0, nenhum.
func budgetLevel(spent, amount int64) int {
	for _, level := range budgetLevels {
		if spent*100 >= amount*int64(level) {
			return level
		}
	}
	return 0
}

// WatchBudgets roda NotifyBudgets a cada interval até ctx terminar.
func (s *Service) WatchBudgets(ctx context.Context, interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		s.routineDone(ctx, RoutineBudgets, "conferência dos orçamentos falhou", s.NotifyBudgets(ctx))
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// NotifyBudgets avisa dos times que chegaram perto da verba do mês ou a atingiram,
// uma vez por mês cada nível.
func (s *Service) NotifyBudgets(ctx context.Context) error {
	price, err := s.store.UsagePrice(ctx)
	if err != nil || price == nil {
		return err
	}
	budgets, err := s.store.TeamBudgets(ctx)
	if budgets = withAmount(budgets); err != nil || len(budgets) == 0 {
		return err
	}
	first, from, to, err := price.month(s.now())
	if err != nil {
		return err
	}
	spent, err := s.teamsTime(ctx, from, to)
	if err != nil {
		return err
	}
	var errs []error
	var people []User
	for _, b := range budgets {
		cost := price.Cost(spent[b.TeamID])
		level := budgetLevel(cost, b.Amount)
		if level == 0 {
			continue
		}
		// O que o aviso precisa é lido antes de marcar: uma falha do banco aqui fica
		// para a próxima rodada.
		team, err := s.store.GetTeam(ctx, b.TeamID)
		if errors.Is(err, ErrNotFound) {
			continue // apagado enquanto isso
		}
		if err == nil && people == nil {
			people, err = s.store.ListUsers(ctx)
		}
		if err != nil {
			errs = append(errs, err)
			continue
		}
		// Marcar vem antes de avisar: com dois control planes, só um avisa. Se este
		// cair aqui, o aviso se perde, e a tela continua mostrando.
		marked, err := s.store.MarkBudget(ctx, b, *price, first, level)
		if err != nil || !marked {
			errs = append(errs, err)
			continue
		}
		s.meter.Decision(DecisionBudgetNotice)
		s.Audit(ctx, Platform, "budget.notice", b.TeamID, fmt.Sprintf("mês=%s nível=%d%%", first.Format("2006-01"), level))
		s.notifyBudget(people, team, *price, b, first, cost, level)
	}
	return errors.Join(errs...)
}

var monthNames = [...]string{"janeiro", "fevereiro", "março", "abril", "maio", "junho", "julho", "agosto", "setembro", "outubro", "novembro", "dezembro"}

func monthOf(t time.Time) string { return monthNames[t.Month()-1] }

// notifyBudget manda só totais: nunca quem gastou, nem em que sandbox.
func (s *Service) notifyBudget(people []User, team Team, price Price, b TeamBudget, month time.Time, spent int64, level int) {
	name, when := notify.Plain(team.Name), monthOf(month)
	values := fmt.Sprintf("%s de %s %s", money(cents(spent)), money(b.Amount), notify.Plain(price.Currency))
	effect, ahead := "Nada foi interrompido.", ""
	if b.Block {
		returns := monthOf(month.AddDate(0, 1, 0))
		effect = fmt.Sprintf("O que está ligado continua, e as pessoas ainda retomam as suas; novas sandboxes esperam até 1º de %s.", returns)
		ahead = fmt.Sprintf(" Em 100%%, novas sandboxes esperam até 1º de %s.", returns)
	}
	for _, p := range budgetReaders(people, b.TeamID, level) {
		var text string
		switch {
		case level < 100:
			text = fmt.Sprintf("O time %s usou %d%% do orçamento de %s: %s. Nada foi interrompido.%s Veja em Configurações > Uso.", name, spent*100/b.Amount, when, values, ahead)
		case Can(p, ManageBudgets, team.Resource()):
			text = fmt.Sprintf("O time %s atingiu o orçamento de %s: %s. %s Você muda o valor em Configurações > Uso.", name, when, values, effect)
		default:
			text = fmt.Sprintf("O time %s atingiu o orçamento de %s: %s. %s Para mudar o valor, fale com a administração.", name, when, values, effect)
		}
		s.Notify(p.ID, text)
	}
}

// cents tira do gasto o que é menos que um centavo.
func cents(v int64) int64 { return v / (moneyUnit / 100) * (moneyUnit / 100) }

// budgetReaders são as pessoas que recebem o aviso, uma vez cada. Perto da verba,
// quem responde pelo time; ao atingi-la, ou sem ninguém no time, também quem
// administra.
func budgetReaders(people []User, teamID string, level int) []User {
	res := Resource{TeamID: teamID}
	var maintainers, admins []User
	for _, p := range people {
		switch {
		case p.Disabled:
		case slices.Contains(relations(p, res), IsMaintainer):
			maintainers = append(maintainers, p)
		case Can(p, ManageBudgets, res):
			admins = append(admins, p)
		}
	}
	if level < 100 && len(maintainers) > 0 {
		return maintainers
	}
	return append(maintainers, admins...)
}

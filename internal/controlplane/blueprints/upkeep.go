package blueprints

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/ids"
)

// Este arquivo é o que uma pessoa escolhe e pede sobre a manutenção de um blueprint. Quem
// leva as rodadas adiante é runs.go.

// Upkeep é a manutenção de um blueprint, como quem o vê a lê.
type Upkeep struct {
	// Test abre uma sandbox de teste com cada versão nova: ela só vale se passar.
	Test bool `json:"test"`
	// Checks são os comandos do teste, do devcontainer.json em vigor.
	Checks []string `json:"checks"`
	// RepoURL e Branch são o que o teste clona; vazio, o workspace começa vazio ou com a cópia salva.
	RepoURL string `json:"repoUrl,omitempty"`
	Branch  string `json:"branch,omitempty"`
	// ConnectionID é a conta de código do teste, que só a pessoa responsável vê.
	ConnectionID string `json:"connectionId,omitempty"`
	// Responsible é quem empresta a conta; nil, ninguém ainda.
	Responsible *Responsible `json:"responsible,omitempty"`
	// Editable diz se quem pergunta pode mudar a manutenção.
	Editable bool `json:"editable"`
}

// Responsible é a pessoa cuja conta e cujos limites a manutenção usa.
type Responsible struct {
	Name string `json:"name"`
	// Me diz que é quem pergunta.
	Me bool `json:"me"`
}

// Por que um blueprint pede a atenção de quem o edita.
const (
	AttentionTest   = "test_failed" // a versão mais nova não passou no teste
	AttentionPaused = "paused"      // as atualizações pararam
)

// Attention diz quais blueprints esperam algo de quem pergunta, pelo id. Quem só vê não
// tem o que fazer, e não aparece.
func (s *Service) Attention(ctx context.Context, user cp.User, list []cp.Blueprint) (map[string]string, error) {
	rejected, err := s.store.RejectedBlueprints(ctx)
	if err != nil {
		return nil, err
	}
	upkeep, err := s.store.ListUpkeep(ctx)
	if err != nil {
		return nil, err
	}
	why := map[string]string{}
	for _, id := range rejected {
		why[id] = AttentionTest
	}
	for _, u := range upkeep {
		if u.PausedReason != "" {
			why[u.BlueprintID] = AttentionPaused
		}
	}
	out := map[string]string{}
	for _, b := range list {
		if reason := why[b.ID]; reason != "" && editable(b, user) {
			out[b.ID] = reason
		}
	}
	return out, nil
}

// UpkeepRequest muda a manutenção de um blueprint.
type UpkeepRequest struct {
	Test    bool   `json:"test"`
	RepoURL string `json:"repoUrl"`
	Branch  string `json:"branch"`
	// ConnectionID é uma conta de código de quem pede; vazio, a plataforma escolhe entre as dela.
	ConnectionID string `json:"connectionId"`
	// Assume põe quem pede como responsável, no lugar de outra pessoa.
	Assume bool `json:"assume"`
}

// Upkeep devolve a manutenção do blueprint a quem o vê.
func (s *Service) Upkeep(ctx context.Context, user cp.User, id string) (Upkeep, error) {
	b, err := s.find(ctx, user, id)
	if err != nil {
		return Upkeep{}, err
	}
	u, err := s.store.Upkeep(ctx, id)
	if err != nil {
		return Upkeep{}, err
	}
	return s.viewUpkeep(ctx, user, b, u)
}

func (s *Service) viewUpkeep(ctx context.Context, user cp.User, b cp.Blueprint, u cp.Upkeep) (Upkeep, error) {
	out := Upkeep{Test: u.Test, Checks: append([]string{}, b.Checks...), Editable: editable(b, user)}
	if out.Editable { // o endereço pode ser de um repositório que os outros não veem
		out.RepoURL, out.Branch = u.RepoURL, u.RepoBranch
	}
	if u.ResponsibleID == "" {
		return out, nil
	}
	person, err := s.store.GetUser(ctx, u.ResponsibleID)
	if errors.Is(err, cp.ErrNotFound) {
		return out, nil
	}
	if err != nil {
		return Upkeep{}, err
	}
	out.Responsible = &Responsible{Name: person.Name, Me: person.ID == user.ID}
	if out.Responsible.Me {
		out.ConnectionID = u.ConnectionID
	}
	return out, nil
}

// SetUpkeep muda a manutenção. Escolher o repositório e a conta, ou assumir, é emprestar
// a própria conta: ninguém escolhe a de outra pessoa.
func (s *Service) SetUpkeep(ctx context.Context, user cp.User, id string, req UpkeepRequest) (Upkeep, error) {
	b, err := s.find(ctx, user, id)
	if err != nil {
		return Upkeep{}, err
	}
	if err := cp.Authorize(user, cp.EditBlueprint, b.Resource()); err != nil {
		return Upkeep{}, err
	}
	u, err := s.store.Upkeep(ctx, id)
	if err != nil {
		return Upkeep{}, err
	}
	before := u
	u.Test = req.Test
	req.RepoURL, req.Branch = strings.TrimSpace(req.RepoURL), strings.TrimSpace(req.Branch)
	moved := req.RepoURL != u.RepoURL || req.Branch != u.RepoBranch
	mine := u.ResponsibleID == user.ID
	switch {
	// Sem mudar o que é lido, a conta não é conferida: quem a perdeu ainda desliga o teste.
	case req.Assume, mine && (moved || req.ConnectionID != u.ConnectionID), u.ResponsibleID == "" && moved:
		if err := s.lend(ctx, user, b, req, &u); err != nil {
			return Upkeep{}, err
		}
	case moved, !mine && req.ConnectionID != "":
		return Upkeep{}, fmt.Errorf("%w: o repositório é lido com a conta de outra pessoa; assuma a manutenção para trocá-lo", cp.ErrConflict)
	}
	u.UpdatedAt = s.now().UTC()
	if err := s.store.SaveUpkeep(ctx, u); err != nil {
		return Upkeep{}, err
	}
	if changed := describeUpkeep(before, u); changed != "" {
		s.sandboxes.Audit(ctx, user, "blueprint.upkeep", id, changed)
	}
	return s.viewUpkeep(ctx, user, b, u)
}

// lend põe a conta de quem pede na manutenção, depois de conferir que ela alcança o
// repositório.
func (s *Service) lend(ctx context.Context, user cp.User, b cp.Blueprint, req UpkeepRequest, u *cp.Upkeep) error {
	if err := cp.Authorize(user, cp.LendBlueprint, b.Resource()); err != nil {
		return err
	}
	if err := cp.CheckOperator(user); err != nil {
		return err
	}
	conn, err := s.sandboxes.TrialConnection(ctx, user, b.TeamID, req.RepoURL, req.Branch, req.ConnectionID)
	if err != nil {
		return err
	}
	u.ResponsibleID, u.RepoURL, u.RepoBranch, u.ConnectionID = user.ID, req.RepoURL, req.Branch, conn.ID
	return nil
}

// describeUpkeep diz o que mudou, sem o endereço da conta.
func describeUpkeep(before, after cp.Upkeep) string {
	var parts []string
	onOff := func(name string, was, is bool) {
		if was != is {
			state := "desligado"
			if is {
				state = "ligado"
			}
			parts = append(parts, name+" "+state)
		}
	}
	onOff("teste", before.Test, after.Test)
	if before.RepoURL != after.RepoURL || before.RepoBranch != after.RepoBranch {
		parts = append(parts, "repositório="+after.RepoURL)
	}
	if before.ConnectionID != after.ConnectionID {
		parts = append(parts, "outra conta de código")
	}
	if before.ResponsibleID != after.ResponsibleID {
		parts = append(parts, "assumiu a manutenção")
	}
	return strings.Join(parts, ", ")
}

// Runs devolve as últimas rodadas do blueprint, sem a saída, a quem o vê.
func (s *Service) Runs(ctx context.Context, user cp.User, id string) ([]cp.BlueprintRun, error) {
	if _, err := s.find(ctx, user, id); err != nil {
		return nil, err
	}
	runs, err := s.store.ListRuns(ctx, id)
	return runs[:min(len(runs), cp.RunsKept)], err
}

// Run devolve uma rodada. A saída só vai a quem edita o blueprint: o teste lê o
// repositório com a conta de alguém.
func (s *Service) Run(ctx context.Context, user cp.User, id, runID string) (cp.BlueprintRun, error) {
	b, err := s.find(ctx, user, id)
	if err != nil {
		return cp.BlueprintRun{}, err
	}
	run, err := s.store.GetRun(ctx, id, runID)
	if err == nil && !editable(b, user) {
		run.Log = ""
	}
	return run, err
}

// RunRequest pede uma rodada agora.
type RunRequest struct {
	// Kind é "test", que confere a versão em vigor.
	Kind string `json:"kind"`
}

// StartRun abre uma rodada agora, com a conta e a vaga de quem pede.
func (s *Service) StartRun(ctx context.Context, user cp.User, id string, req RunRequest) (cp.BlueprintRun, error) {
	b, err := s.find(ctx, user, id)
	if err != nil {
		return cp.BlueprintRun{}, err
	}
	if err := errors.Join(cp.Authorize(user, cp.EditBlueprint, b.Resource()), cp.CheckOperator(user)); err != nil {
		return cp.BlueprintRun{}, err
	}
	if req.Kind != cp.RunTest {
		return cp.BlueprintRun{}, fmt.Errorf("%w: o tipo de rodada é test", cp.ErrInvalidInput)
	}
	if _, err := s.latestVersion(ctx, id); err != nil {
		return cp.BlueprintRun{}, err
	}
	run := cp.BlueprintRun{
		ID: ids.New("run-"), BlueprintID: id, Kind: cp.RunTest, Reason: cp.RunByHand, State: cp.RunWaiting, Version: b.Version,
		ResponsibleID: user.ID, CreatedAt: s.now().UTC(),
	}
	if err := s.startRun(ctx, run, nil); err != nil {
		return cp.BlueprintRun{}, err
	}
	s.sandboxes.Audit(ctx, user, "blueprint.test", id, "versão "+strconv.Itoa(b.Version))
	return run, nil
}

// startRun abre a rodada, com a versão dela, se há uma. Um blueprint tem uma por vez.
func (s *Service) startRun(ctx context.Context, run cp.BlueprintRun, v *cp.BlueprintVersion) error {
	err := s.store.StartRun(ctx, run, v)
	if errors.Is(err, cp.ErrConflict) {
		if active, activeErr := s.activeRun(ctx, run.BlueprintID); activeErr == nil && active != nil {
			return &TrialRunningError{active.Version}
		}
	}
	if err == nil {
		s.wake()
	}
	return err
}

// CancelRun encerra a rodada em curso: a versão dela não vale, e a atual continua.
func (s *Service) CancelRun(ctx context.Context, user cp.User, id, runID string) error {
	b, err := s.find(ctx, user, id)
	if err != nil {
		return err
	}
	if err := cp.Authorize(user, cp.EditBlueprint, b.Resource()); err != nil {
		return err
	}
	run, err := s.store.GetRun(ctx, id, runID)
	if err != nil {
		return err
	}
	if run.FinishedAt != nil {
		return fmt.Errorf("%w: esta rodada já terminou", cp.ErrConflict)
	}
	if err := s.cancel(ctx, run, "cancelada por "+user.Name); err != nil {
		return err
	}
	s.sandboxes.Audit(ctx, user, "blueprint.run_cancel", id, "versão "+strconv.Itoa(run.Version))
	return nil
}

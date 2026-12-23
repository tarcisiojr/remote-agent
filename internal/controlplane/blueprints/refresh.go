package blueprints

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/devcontainer"
	"remote-agents/internal/controlplane/recurrence"
	"remote-agents/internal/ids"
)

// Este arquivo atualiza um blueprint com os mesmos arquivos: refaz a imagem dele, na data
// escolhida ou quando surge a correção de uma falha dela, e leva o workspace salvo ao
// código de agora. A versão nova passa pelo mesmo caminho de uma
// edição: construção, verificação e teste.

const (
	// maxFailures é quantas atualizações seguidas falham antes de a manutenção parar.
	maxFailures = 3
	// fixEvery é de quanto em quanto tempo, no máximo, uma correção refaz a imagem.
	fixEvery = 7 * 24 * time.Hour
)

// Por que as atualizações de um blueprint pararam.
const (
	PausedPerson    = "person"
	PausedAccount   = "account"
	PausedFailures  = "failures"
	PausedChanged   = "changed"
	PausedWorkspace = "workspace"
)

var pausedText = map[string]string{
	PausedPerson:    "a pessoa que emprestava a conta não pode mais manter este blueprint",
	PausedAccount:   "a conta de código do teste foi removida",
	PausedFailures:  strconv.Itoa(maxFailures) + " atualizações seguidas falharam",
	PausedChanged:   "outra pessoa mudou os arquivos, e quem empresta a conta precisa confirmar",
	PausedWorkspace: "sem Dockerfile, só há o workspace salvo para atualizar, e falta confirmar isso",
}

// ErrNoRefresh é a recusa de atualizar um blueprint que não tem nem uma imagem a refazer nem
// um workspace salvo.
var ErrNoRefresh = errors.New("este blueprint usa uma imagem pronta e não guarda um workspace: não há o que atualizar")

// inForce é a edição que vale; false, vale o original.
func inForce(versions []cp.BlueprintVersion) (cp.BlueprintVersion, bool) {
	i := slices.IndexFunc(versions, func(v cp.BlueprintVersion) bool { return v.Status == cp.VersionReady })
	if i < 0 {
		return cp.BlueprintVersion{}, false
	}
	return versions[i], true
}

// editedAfter diz se uma pessoa salvou algo depois da versão. As automáticas têm os mesmos
// arquivos da que valia, e não contam.
func editedAfter(versions []cp.BlueprintVersion, version int) bool {
	return slices.ContainsFunc(versions, func(v cp.BlueprintVersion) bool { return !v.Automatic && v.Version > version })
}

// refreshable é a versão que uma atualização refaria; ErrNoRefresh, se não há uma. Num
// blueprint salvo que ninguém editou, ela tem o número 0 e os arquivos do original.
func (s *Service) refreshable(ctx context.Context, b cp.Blueprint) (cp.BlueprintVersion, []cp.BlueprintVersion, error) {
	versions, err := s.store.ListBlueprintVersions(ctx, b.ID)
	if err != nil {
		return cp.BlueprintVersion{}, nil, err
	}
	v, ok := inForce(versions)
	if v.Dockerfile == "" && b.TemplateVolume == "" {
		return cp.BlueprintVersion{}, versions, ErrNoRefresh
	}
	if !ok {
		v = cp.BlueprintVersion{BlueprintID: b.ID, Devcontainer: s.render(b), Status: cp.VersionReady}
	}
	return v, versions, nil
}

// kindOf é o que a atualização automática faz. Uma correção só pede a imagem nova.
func kindOf(u cp.Upkeep, reason string) string {
	if u.Workspace && reason != cp.RunByFix {
		return cp.RunWorkspace
	}
	return cp.RunImage
}

// checkKind recusa a atualização que não tem o que fazer naquela versão.
func checkKind(kind string, b cp.Blueprint, v cp.BlueprintVersion, repoURL string) error {
	switch {
	case kind == cp.RunImage && v.Dockerfile == "" && b.TemplateVolume != "":
		return fmt.Errorf("%w: sem Dockerfile, o que dá para atualizar é o código do workspace salvo", cp.ErrInvalidInput)
	case kind == cp.RunImage && v.Dockerfile == "", kind == cp.RunWorkspace && b.TemplateVolume == "":
		return ErrNoRefresh
	case kind == cp.RunWorkspace && repoURL == "":
		return fmt.Errorf("%w: escolha o repositório de onde vem o código do workspace salvo", cp.ErrInvalidInput)
	}
	return nil
}

// unconfirmed diz se a atualização foi ligada só para a imagem, e a versão em vigor não tem
// mais o que refazer: levar o código novo ao workspace é outra escolha, que falta fazer.
func unconfirmed(u cp.Upkeep, b cp.Blueprint, v cp.BlueprintVersion) bool {
	return u.Refresh && !u.Workspace && v.Dockerfile == "" && b.TemplateVolume != ""
}

// latestOf é o número da versão mais nova; 0, se ninguém editou.
func latestOf(versions []cp.BlueprintVersion) int {
	if len(versions) == 0 {
		return 0
	}
	return versions[0].Version
}

func sourceOf(v cp.BlueprintVersion) string { return cp.ImageSource(v.Devcontainer, v.Dockerfile) }

// refreshDue começa a atualização mais atrasada, se nenhuma outra está em curso na
// instalação: elas constroem sem cache, e uma por vez não disputa a máquina.
func (s *Service) refreshDue(ctx context.Context, active []cp.BlueprintRun) error {
	// A que espera uma vaga já construiu, e pode esperar dias: não segura as outras.
	if slices.ContainsFunc(active, func(r cp.BlueprintRun) bool { return r.Kind != cp.RunTest && r.State != cp.RunWaiting }) {
		return nil
	}
	list, err := s.store.ListUpkeep(ctx) // a mais atrasada vem antes
	if err != nil {
		return err
	}
	var errs []error
	for _, u := range list {
		if !u.Refresh || u.PausedReason != "" || slices.ContainsFunc(active, func(r cp.BlueprintRun) bool { return r.BlueprintID == u.BlueprintID }) {
			continue
		}
		started, err := s.refreshIfDue(ctx, u)
		if err != nil {
			errs = append(errs, fmt.Errorf("blueprint %s: %w", u.BlueprintID, err))
		}
		if started {
			break
		}
	}
	return errors.Join(errs...)
}

// refreshIfDue atualiza o blueprint se a hora dele chegou ou se surgiu uma correção, e diz
// se começou uma atualização.
func (s *Service) refreshIfDue(ctx context.Context, u cp.Upkeep) (started bool, err error) {
	now := s.now()
	due := u.NextRunAt != nil && !u.NextRunAt.After(now)
	if due || u.NextRunAt == nil { // sem data, o banco voltou de um backup
		schedule, err := recurrence.Parse(u.Cron, u.TimeZone, now, recurrence.Daily)
		if err != nil {
			return false, err
		}
		next := schedule.Next(now).UTC() // as horas perdidas não se acumulam
		won, err := s.store.AdvanceUpkeep(ctx, u.BlueprintID, u.NextRunAt, next)
		if err != nil || !won || !due {
			return false, err
		}
		started, err := s.refresh(ctx, u, cp.RunBySchedule, "")
		if err != nil { // a data volta, para tentar de novo
			_, undo := s.store.AdvanceUpkeep(context.WithoutCancel(ctx), u.BlueprintID, &next, *u.NextRunAt)
			err = errors.Join(err, undo)
		}
		return started, err
	}
	if !u.OnFix {
		return false, nil
	}
	digest, err := s.fixToApply(ctx, u)
	if err != nil || digest == "" {
		return false, err
	}
	return s.refresh(ctx, u, cp.RunByFix, digest)
}

// refresh faz a atualização que ninguém pediu agora, com a conta da pessoa responsável.
func (s *Service) refresh(ctx context.Context, u cp.Upkeep, reason, digest string) (bool, error) {
	b, err := s.ByID(ctx, u.BlueprintID)
	if errors.Is(err, cp.ErrInvalidInput) { // saiu do catálogo
		return false, nil
	}
	if err != nil {
		return false, err
	}
	current, versions, err := s.refreshable(ctx, b)
	kind := kindOf(u, reason)
	if errors.Is(err, ErrNoRefresh) { // a tela diz
		return false, nil
	}
	if err == nil && checkKind(kind, b, current, u.RepoURL) != nil {
		if unconfirmed(u, b, current) {
			return false, s.pause(ctx, u, b, PausedWorkspace)
		}
		return false, nil
	}
	if err != nil {
		return false, err
	}
	user, why, err := s.lender(ctx, u, b, sourceOf(current))
	if err != nil {
		return false, err
	}
	if why != "" {
		return false, s.pause(ctx, u, b, why)
	}
	if editedAfter(versions, current.Version) {
		return false, s.skip(ctx, u, b, reason, digest, "há uma versão que ainda não vale")
	}
	// Construir só para o teste esperar semanas não adianta nada.
	if why, err := s.trialBlocked(ctx, user, b); err != nil || why != "" {
		return false, cmp.Or(err, s.skipBlocked(ctx, u, b, reason, why))
	}
	run, err := s.rebuild(ctx, b, current, edition{
		by: user, kind: kind, reason: reason, fixDigest: digest, repo: trialRepo{u.RepoURL, u.RepoBranch, u.ConnectionID}, after: latestOf(versions),
	})
	switch {
	case errors.Is(err, cp.ErrConflict): // alguém salvou neste instante
		return false, s.skip(ctx, u, b, reason, digest, "há uma versão que ainda não vale")
	case errors.Is(err, cp.ErrInvalidInput):
		return false, s.skip(ctx, u, b, reason, digest, err.Error())
	case err != nil:
		return false, err
	}
	s.sandboxes.Audit(ctx, platform, "blueprint.refresh", b.ID, "versão "+strconv.Itoa(run.Version)+s.lentBy(ctx, user.ID))
	return true, nil
}

// rebuild refaz current como uma versão automática, com a imagem sem cache. e.kind diz se o
// workspace salvo também recebe o código de agora.
func (s *Service) rebuild(ctx context.Context, b cp.Blueprint, current cp.BlueprintVersion, e edition) (cp.BlueprintRun, error) {
	f, _, err := devcontainer.Parse([]byte(current.Devcontainer))
	if err != nil {
		return cp.BlueprintRun{}, fmt.Errorf("%w: %w", cp.ErrInvalidInput, err)
	}
	e.automatic, e.test = true, true
	e.devcontainer, e.dockerfile = current.Devcontainer, current.Dockerfile
	_, run, _, err := s.publish(ctx, b, f, e)
	return run, err
}

// lender é a pessoa que empresta a conta e a vaga. Se ela não pode mais, ou se o que
// rodaria não é o que ela aceitou, diz por quê.
func (s *Service) lender(ctx context.Context, u cp.Upkeep, b cp.Blueprint, source string) (user cp.User, paused string, err error) {
	if u.ResponsibleID == "" {
		return user, PausedPerson, nil
	}
	user, err = s.store.GetUser(ctx, u.ResponsibleID)
	if errors.Is(err, cp.ErrNotFound) {
		return user, PausedPerson, nil
	}
	if err != nil {
		return user, "", err
	}
	if !b.UsableBy(user) || cp.CheckOperator(user) != nil || cp.Authorize(user, cp.LendBlueprint, b.Resource()) != nil {
		return user, PausedPerson, nil
	}
	if u.ConnectionID != "" {
		var missing *cp.AccountMissingError
		_, err := s.sandboxes.TrialConnection(ctx, user, b.TeamID, u.RepoURL, u.RepoBranch, u.ConnectionID)
		if errors.As(err, &missing) {
			return user, PausedAccount, nil
		}
		// As regras que não deixam ler o repositório falham no teste, que diz qual foi.
		if err != nil && !refused(err) {
			return user, "", err
		}
	}
	if u.Approved != source {
		return user, PausedChanged, nil
	}
	failing, err := s.failing(ctx, u)
	if failing {
		return user, PausedFailures, err
	}
	return user, "", err
}

// lent diz se a pessoa ainda empresta o que a rodada automática usa: a conta dela, para
// aqueles arquivos, naquele repositório.
func lent(u cp.Upkeep, run cp.BlueprintRun, v cp.BlueprintVersion) bool {
	return u.Refresh && (u.Workspace || run.Kind != cp.RunWorkspace) && u.ResponsibleID == run.ResponsibleID && u.Approved == sourceOf(v) &&
		u.RepoURL == run.RepoURL && u.RepoBranch == run.RepoBranch && u.ConnectionID == run.ConnectionID
}

// cancelUnlent encerra a rodada automática cuja conta deixou de ser emprestada, em qualquer
// ponto dela, e diz se encerrou.
func (s *Service) cancelUnlent(ctx context.Context, run cp.BlueprintRun, v cp.BlueprintVersion) (bool, error) {
	if !automatic(run) {
		return false, nil
	}
	u, err := s.store.Upkeep(ctx, run.BlueprintID)
	if err != nil || lent(u, run, v) {
		return false, err
	}
	return true, s.cancel(ctx, run, "cancelada: a conta deixou de ser emprestada")
}

// failing diz se as últimas atualizações automáticas falharam. As canceladas e as adiadas
// não contam, e mexer na manutenção recomeça a conta.
func (s *Service) failing(ctx context.Context, u cp.Upkeep) (bool, error) {
	runs, err := s.store.ListRuns(ctx, u.BlueprintID)
	if err != nil {
		return false, err
	}
	failures := 0
	for _, r := range runs {
		if r.FinishedAt == nil || !r.FinishedAt.After(u.UpdatedAt) || r.State == cp.RunDone {
			break
		}
		if r.State == cp.RunFailed && automatic(r) {
			failures++
		}
	}
	return failures >= maxFailures, nil
}

// automatic diz se ninguém pediu a rodada.
func automatic(r cp.BlueprintRun) bool {
	return r.Reason == cp.RunBySchedule || r.Reason == cp.RunByFix
}

// pause para as atualizações e avisa, uma vez.
func (s *Service) pause(ctx context.Context, u cp.Upkeep, b cp.Blueprint, reason string) error {
	paused, err := s.store.PauseUpkeep(ctx, u.BlueprintID, reason)
	if err != nil || !paused {
		return err
	}
	s.sandboxes.Audit(ctx, platform, "blueprint.upkeep_paused", u.BlueprintID, pausedText[reason]+s.lentBy(ctx, u.ResponsibleID))
	owner := s.ownerOf(ctx, cp.BlueprintRun{ResponsibleID: u.ResponsibleID}, b)
	s.tell(owner, u.ResponsibleID, b.Name, "as atualizações automáticas pararam: "+pausedText[reason]+". Abra o blueprint para retomá-las.")
	return nil
}

// trialBlocked diz por que o teste da atualização ficaria à espera por tempo demais: a
// verba do time acabou, ou o limite de ligadas não deixa nenhum abrir. Vazio, ele pode
// começar.
func (s *Service) trialBlocked(ctx context.Context, user cp.User, b cp.Blueprint) (string, error) {
	var reached *cp.TeamBudgetError
	if errors.As(s.sandboxes.CheckTrialBudget(ctx, user, b), &reached) {
		return "o time atingiu o orçamento de " + reached.MonthText(), nil
	}
	whose, err := s.sandboxes.TrialNoRoom(ctx, user, b)
	switch whose {
	case cp.TrialNoRoomTeam:
		return "o time só pode ter uma sandbox ligada, e o teste precisa de outra vaga", err
	case cp.TrialNoRoomPerson:
		return "cada pessoa só pode ter uma sandbox ligada, e o teste precisa de outra vaga", err
	}
	return "", err
}

// skipBlocked pula a atualização cujo teste não abriria. A correção fica sem a imagem que
// a motivou, para ser tentada assim que ele puder abrir, e é contada uma vez só.
func (s *Service) skipBlocked(ctx context.Context, u cp.Upkeep, b cp.Blueprint, reason, why string) error {
	if reason == cp.RunByFix {
		runs, err := s.store.ListRuns(ctx, b.ID)
		if err != nil || len(runs) > 0 && blockedFix(runs[0]) {
			return err
		}
	}
	return s.skip(ctx, u, b, reason, "", why)
}

// blockedFix diz se a rodada é a de uma correção pulada porque o teste não abriria.
func blockedFix(r cp.BlueprintRun) bool { return r.Reason == cp.RunByFix && r.FixDigest == "" }

// skip deixa no histórico a atualização que não aconteceu.
func (s *Service) skip(ctx context.Context, u cp.Upkeep, b cp.Blueprint, reason, digest, why string) error {
	run := cp.BlueprintRun{
		ID: ids.New("run-"), BlueprintID: u.BlueprintID, Kind: kindOf(u, reason), Reason: reason, FixDigest: digest, State: cp.RunQueued, Version: b.Version,
		ResponsibleID: u.ResponsibleID, CreatedAt: s.now().UTC(),
	}
	err := s.store.StartRun(ctx, run, nil)
	if errors.Is(err, cp.ErrConflict) { // a rodada de quem salvou neste instante
		return nil
	}
	if err != nil {
		return err
	}
	return s.finish(ctx, run, subject{blueprint: b, current: b.Version}, outcome{state: cp.RunSkipped, reason: why})
}

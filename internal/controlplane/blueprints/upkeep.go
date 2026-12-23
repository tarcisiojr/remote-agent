package blueprints

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/recurrence"
	"remote-agents/internal/ids"
)

// Este arquivo é o que uma pessoa escolhe e pede sobre a manutenção de um blueprint. Quem
// leva as rodadas adiante é runs.go.

// Upkeep é a manutenção de um blueprint, como quem o vê a lê.
type Upkeep struct {
	// Test abre uma sandbox de teste com cada versão nova: ela só vale se passar.
	Test bool `json:"test"`
	// Refresh refaz a imagem em cada hora de Cron, no fuso TimeZone; NextRunAt é a próxima.
	Refresh   bool       `json:"refresh"`
	Cron      string     `json:"cron,omitempty"`
	TimeZone  string     `json:"timeZone,omitempty"`
	NextRunAt *time.Time `json:"nextRunAt,omitempty"`
	// Workspace também leva o workspace salvo ao código de agora, e o salva de novo.
	Workspace bool `json:"workspace"`
	// OnFix também refaz a imagem quando surge a correção de uma falha dela.
	OnFix bool `json:"onFix"`
	// Refreshable diz se há o que atualizar: um Dockerfile em vigor ou, com Saved, um
	// workspace salvo. InForce são os arquivos em vigor, que quem empresta a conta lê antes
	// de aceitar.
	Refreshable bool     `json:"refreshable"`
	Saved       bool     `json:"saved"`
	InForce     *InForce `json:"inForce,omitempty"`
	// Paused diz por que as atualizações pararam; nil, não pararam.
	Paused *Paused `json:"paused,omitempty"`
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
	// NoRoom diz a quem edita que o teste nunca abriria com a vaga dele, porque o limite é
	// de uma sandbox ligada: "person", o de cada pessoa, ou "team", o do time.
	NoRoom string `json:"noRoom,omitempty"`
}

// InForce são os arquivos que uma atualização roda. Digest é o resumo deles.
type InForce struct {
	Version      int    `json:"version"`
	Devcontainer string `json:"devcontainer"`
	Dockerfile   string `json:"dockerfile"`
	Digest       string `json:"digest"`
}

// Responsible é a pessoa cuja conta e cujos limites a manutenção usa.
type Responsible struct {
	Name string `json:"name"`
	// Me diz que é quem pergunta.
	Me bool `json:"me"`
}

// Paused é por que as atualizações pararam: Reason é o código, e Message, o texto.
type Paused struct {
	Reason  string `json:"reason"`
	Message string `json:"message"`
}

// Por que um blueprint pede a atenção de quem o edita.
const (
	AttentionRejected = "rejected" // a versão mais nova não vale: o teste falhou ou foi cancelado
	AttentionPaused   = "paused"   // as atualizações pararam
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
		why[id] = AttentionRejected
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
	Test bool `json:"test"`
	// Refresh exige Test e a conta de quem pede: ligar é aceitar que as atualizações a usem.
	Refresh  bool   `json:"refresh"`
	Cron     string `json:"cron"`
	TimeZone string `json:"timeZone"`
	OnFix    bool   `json:"onFix"`
	// Workspace exige Refresh, RepoURL e um blueprint com workspace salvo. Sem Dockerfile, é o
	// que há para atualizar.
	Workspace bool   `json:"workspace"`
	RepoURL   string `json:"repoUrl"`
	Branch    string `json:"branch"`
	// ConnectionID é uma conta de código de quem pede; vazio, a plataforma escolhe entre as dela.
	ConnectionID string `json:"connectionId"`
	// Assume põe quem pede como responsável, no lugar de outra pessoa. É também como a
	// própria responsável confirma os arquivos que outra pessoa mudou e retoma o que parou.
	Assume bool `json:"assume"`
	// FilesDigest é o Digest dos arquivos em vigor que a pessoa leu. Ligar a atualização,
	// assumi-la ou retomá-la é aceitar que eles rodem com a conta dela, e só eles.
	FilesDigest string `json:"filesDigest"`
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
	current, _, err := s.refreshable(ctx, b)
	if err != nil && !errors.Is(err, ErrNoRefresh) {
		return Upkeep{}, err
	}
	out := Upkeep{Test: u.Test, Refresh: u.Refresh, Cron: u.Cron, TimeZone: u.TimeZone, NextRunAt: u.NextRunAt, OnFix: u.OnFix, Workspace: u.Workspace, Refreshable: err == nil, Saved: b.TemplateVolume != "", Checks: append([]string{}, b.Checks...), Editable: editable(b, user)}
	if out.Editable { // o endereço pode ser de um repositório que os outros não veem
		out.RepoURL, out.Branch = u.RepoURL, u.RepoBranch
		if out.NoRoom, err = s.sandboxes.TrialNoRoom(ctx, user, b); err != nil {
			return Upkeep{}, err
		}
	}
	if out.Refreshable {
		out.InForce = &InForce{Version: current.Version, Devcontainer: current.Devcontainer, Dockerfile: current.Dockerfile, Digest: sourceOf(current)}
	}
	reason := u.PausedReason
	if reason == "" && out.Refreshable && unconfirmed(u, b, current) {
		reason = PausedWorkspace // antes da data em que ela pararia
	}
	if reason != "" {
		// Parada por outro motivo, os arquivos podem ter mudado: é isso que falta aceitar.
		// Sem a conta, a pessoa escolhe outra antes.
		if reason != PausedAccount && out.Refreshable && u.Approved != sourceOf(current) {
			reason = PausedChanged
		}
		out.Paused, out.NextRunAt = &Paused{Reason: reason, Message: pausedText[reason]}, nil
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
	starts := req.Refresh && (!u.Refresh || req.Workspace && !u.Workspace) // passa a usar a conta para mais
	switch {
	// Sem mudar o que é lido, a conta não é conferida: quem a perdeu ainda desliga o teste.
	case req.Assume, starts && (mine || u.ResponsibleID == ""), mine && (moved || req.ConnectionID != u.ConnectionID), u.ResponsibleID == "" && moved:
		if err := s.lend(ctx, user, b, req, &u); err != nil {
			return Upkeep{}, err
		}
	case starts:
		return Upkeep{}, fmt.Errorf("%w: as atualizações usariam a conta de outra pessoa; assuma a manutenção para ligá-las", cp.ErrConflict)
	case moved, !mine && req.ConnectionID != "":
		return Upkeep{}, fmt.Errorf("%w: o repositório é lido com a conta de outra pessoa; assuma a manutenção para trocá-lo", cp.ErrConflict)
	}
	if err := s.setRefresh(ctx, b, req, before, &u); err != nil {
		return Upkeep{}, err
	}
	u.UpdatedAt = s.now().UTC()
	if err := s.store.SaveUpkeep(ctx, u); err != nil {
		return Upkeep{}, err
	}
	if changed := describeUpkeep(before, u); changed != "" {
		s.sandboxes.Audit(ctx, user, "blueprint.upkeep", id, changed)
	}
	if err := s.stopUnlent(ctx, id); err != nil { // Round confere de novo
		s.log.WarnContext(ctx, "a rodada de uma conta que deixou de ser emprestada não parou agora", "blueprint", id, "erro", err)
	}
	return s.viewUpkeep(ctx, user, b, u)
}

// setRefresh muda o que é atualizado, e quando. Ligar, ou assumir, é aceitar rodar os arquivos
// que valem agora com a própria conta.
func (s *Service) setRefresh(ctx context.Context, b cp.Blueprint, req UpkeepRequest, before cp.Upkeep, u *cp.Upkeep) error {
	u.Refresh, u.OnFix, u.Workspace = req.Refresh, req.Refresh && req.OnFix, req.Refresh && req.Workspace
	if !u.Refresh { // o horário fica, para quando ligarem de novo
		u.NextRunAt, u.PausedReason, u.Approved = nil, "", ""
		return nil
	}
	if !req.Test {
		return fmt.Errorf("%w: a atualização automática só publica o que passou no teste; ligue o teste", cp.ErrInvalidInput)
	}
	now := s.now()
	schedule, err := recurrence.Parse(req.Cron, req.TimeZone, now, recurrence.Daily)
	if err != nil {
		return err
	}
	u.Cron, u.TimeZone = recurrence.Clean(req.Cron), req.TimeZone
	accepts := req.Assume || !before.Refresh || u.Workspace && !before.Workspace
	changes := u.Workspace != before.Workspace || u.Workspace && u.RepoURL != before.RepoURL
	resumes := accepts || u.PausedReason == PausedAccount && u.ConnectionID != before.ConnectionID
	if resumes || changes {
		current, _, err := s.refreshable(ctx, b)
		if err == nil {
			err = checkKind(kindOf(*u, cp.RunBySchedule), b, current, u.RepoURL)
		}
		if err != nil {
			return err
		}
		source := sourceOf(current)
		if accepts && req.FilesDigest != source {
			return fmt.Errorf("%w: os arquivos em vigor não são os que você leu; leia os da %s e confirme de novo", cp.ErrConflict, versionText(current.Version))
		}
		if accepts {
			u.Approved = source
		}
		if resumes {
			u.PausedReason = ""
		}
		if resumes && u.Approved != source { // trocar a conta não é aceitar os arquivos
			u.PausedReason = PausedChanged
		}
	}
	if u.NextRunAt == nil || u.Cron != before.Cron || u.TimeZone != before.TimeZone || before.PausedReason != u.PausedReason {
		next := schedule.Next(now).UTC()
		u.NextRunAt = &next
	}
	return nil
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

// trialRepo é o que um teste lê, e com que conta.
type trialRepo struct{ url, branch, connectionID string }

// repoOf é o que o teste pedido por user lê, com uma conta dele. Se foi outra pessoa que
// escolheu o repositório, seen precisa ser ele: a pessoa viu o que a conta dela vai ler.
func (s *Service) repoOf(ctx context.Context, user cp.User, b cp.Blueprint, u cp.Upkeep, seen string) (trialRepo, error) {
	repo := trialRepo{u.RepoURL, u.RepoBranch, u.ConnectionID}
	if u.RepoURL == "" || u.ResponsibleID == user.ID {
		return repo, nil
	}
	if seen != u.RepoURL {
		return repo, fmt.Errorf("%w: o teste leria %s com a sua conta de código, e foi outra pessoa que o escolheu; confira e peça de novo", cp.ErrConflict, u.RepoURL)
	}
	conn, err := s.sandboxes.TrialConnection(ctx, user, b.TeamID, u.RepoURL, u.RepoBranch, "")
	if err != nil && !refused(err) { // a recusa aparece no teste, que diz por quê
		return repo, err
	}
	repo.connectionID = conn.ID
	return repo, nil
}

// stopUnlent encerra a rodada automática em curso, se a mudança tirou dela a conta.
func (s *Service) stopUnlent(ctx context.Context, id string) error {
	run, err := s.activeRun(ctx, id)
	if err != nil || run == nil {
		return err
	}
	about, found, err := s.subjectOf(ctx, *run)
	if err != nil || !found {
		return err
	}
	_, err = s.cancelUnlent(ctx, *run, about.version)
	return err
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
	onOff("atualização", before.Refresh, after.Refresh)
	onOff("atualização do workspace salvo", before.Workspace, after.Workspace)
	onOff("atualização por correção", before.OnFix, after.OnFix)
	if after.Refresh && (before.Cron != after.Cron || before.TimeZone != after.TimeZone) {
		parts = append(parts, "horário="+after.Cron+" "+after.TimeZone)
	}
	if before.PausedReason != "" && after.PausedReason == "" && after.Refresh {
		parts = append(parts, "retomada")
	}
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
	// Kind é "test", que confere a versão em vigor; "image", que refaz a imagem dela e a
	// publica se passar no teste; ou "workspace", que também leva o workspace salvo ao código
	// de agora, e não precisa de um Dockerfile.
	Kind string `json:"kind"`
	// TestRepo é o repositório do teste que a pessoa viu; exigido se outra o escolheu.
	TestRepo string `json:"testRepo"`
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
	if req.Kind != cp.RunTest && req.Kind != cp.RunImage && req.Kind != cp.RunWorkspace {
		return cp.BlueprintRun{}, fmt.Errorf("%w: o tipo de rodada é test, image ou workspace", cp.ErrInvalidInput)
	}
	upkeep, err := s.store.Upkeep(ctx, id)
	if err != nil {
		return cp.BlueprintRun{}, err
	}
	repo, err := s.repoOf(ctx, user, b, upkeep, req.TestRepo)
	if err != nil {
		return cp.BlueprintRun{}, err
	}
	if req.Kind != cp.RunTest {
		return s.refreshNow(ctx, user, b, req.Kind, repo)
	}
	if _, err := s.latestVersion(ctx, id); err != nil {
		return cp.BlueprintRun{}, err
	}
	run := cp.BlueprintRun{
		ID: ids.New("run-"), BlueprintID: id, Kind: cp.RunTest, Reason: cp.RunByHand, State: cp.RunWaiting, Version: b.Version,
		ResponsibleID: user.ID, RepoURL: repo.url, RepoBranch: repo.branch, ConnectionID: repo.connectionID, CreatedAt: s.now().UTC(),
	}
	if err := s.startRun(ctx, run, nil); err != nil {
		return cp.BlueprintRun{}, err
	}
	s.sandboxes.Audit(ctx, user, "blueprint.test", id, "versão "+strconv.Itoa(b.Version))
	return run, nil
}

// refreshNow atualiza o blueprint porque a pessoa pediu, com a conta e a vaga dela.
func (s *Service) refreshNow(ctx context.Context, user cp.User, b cp.Blueprint, kind string, repo trialRepo) (cp.BlueprintRun, error) {
	current, versions, err := s.refreshable(ctx, b)
	if err == nil {
		err = checkKind(kind, b, current, repo.url)
	}
	if err != nil {
		return cp.BlueprintRun{}, err
	}
	latest, err := s.latestVersion(ctx, b.ID)
	if err != nil { // o que falta terminar vem antes
		return cp.BlueprintRun{}, err
	}
	if editedAfter(versions, current.Version) {
		return cp.BlueprintRun{}, fmt.Errorf("%w: há uma versão mais nova que não vale; corrija-a, ou salve de novo os arquivos da %s", cp.ErrConflict, versionText(current.Version))
	}
	run, err := s.rebuild(ctx, b, current, edition{by: user, kind: kind, reason: cp.RunByHand, repo: repo, after: latest})
	if err != nil {
		return cp.BlueprintRun{}, err
	}
	s.sandboxes.Audit(ctx, user, "blueprint.refresh", b.ID, "versão "+strconv.Itoa(run.Version))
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

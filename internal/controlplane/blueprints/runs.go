package blueprints

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/provider"
	"remote-agents/internal/ids"
	"remote-agents/internal/protocol"
)

// Este arquivo leva cada rodada da manutenção até o fim. Tudo parte do banco: a situação
// da versão diz em que ponto a rodada está, e um reinício continua daí.

// Prazos de uma rodada. Os da preparação e dos comandos são do agentd.
const (
	trialLimit    = 40 * time.Minute // desde a criação da sandbox de teste
	longWait      = 24 * time.Hour   // à espera de uma vaga, até avisar
	maxAttempts   = 2                // sandboxes que caem antes de responder
	activeEvery   = 5 * time.Second  // entre as passadas, com uma rodada andando
	canceledNote  = "\nCancelada antes de valer.\n"
	overriddenRun = "cancelada por uma edição"
)

// Meter recebe as medidas da manutenção. Nenhuma leva o blueprint.
type Meter interface {
	Routine(name string, err error)
	// BlueprintRun conta cada rodada terminada, com quanto levou.
	BlueprintRun(kind, reason, result string, took time.Duration)
	// BlueprintUpkeep diz quantas rodadas esperam uma vaga e quantas manutenções pararam.
	BlueprintUpkeep(waiting, paused int)
}

type noMeter struct{}

func (noMeter) Routine(string, error)                              {}
func (noMeter) BlueprintRun(string, string, string, time.Duration) {}
func (noMeter) BlueprintUpkeep(int, int)                           {}

// UseMeter liga as medidas. Chame antes de começar a atender.
func (s *Service) UseMeter(m Meter) { s.meter = m }

// UseClock troca o relógio, para os testes.
func (s *Service) UseClock(now func() time.Time) { s.now = now }

// builds são as construções e as cópias de workspace deste processo, para uma edição poder
// encerrá-las.
type builds struct {
	mu      sync.Mutex
	cancels map[string]context.CancelFunc // por imagem, ou pelo id da rodada que salva
	tries   map[string]int                // cópias do workspace começadas, por rodada
}

// try conta mais uma cópia da rodada, e diz se ainda pode começar.
func (b *builds) try(run string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.tries == nil {
		b.tries = map[string]int{}
	}
	if b.tries[run] >= maxCopies {
		return false
	}
	b.tries[run]++
	return true
}

// forget esquece as cópias de uma rodada que terminou.
func (b *builds) forget(run string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.tries, run)
}

func (b *builds) start(ctx context.Context, image string) (context.Context, func()) {
	ctx, cancel := context.WithCancel(ctx)
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.cancels == nil {
		b.cancels = map[string]context.CancelFunc{}
	}
	b.cancels[image] = cancel
	return ctx, func() {
		b.stop(image)
	}
}

// has diz se há um trabalho em curso com esse nome neste processo.
func (b *builds) has(name string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	_, ok := b.cancels[name]
	return ok
}

// stop encerra a construção da imagem, se ela é deste processo.
func (b *builds) stop(image string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if cancel, ok := b.cancels[image]; ok {
		cancel()
		delete(b.cancels, image)
	}
}

// platform assina o que a manutenção faz sozinha.
var platform = cp.User{ID: "platform", Name: "Plataforma"}

// TrialRunningError é a recusa de mexer num blueprint com uma versão em teste.
type TrialRunningError struct{ Version int }

func (e *TrialRunningError) Error() string {
	return "a " + versionText(e.Version) + " ainda está sendo testada; espere o resultado ou cancele o teste"
}

func (e *TrialRunningError) Unwrap() error { return cp.ErrConflict }

// Watch leva as rodadas adiante a cada interval, e mais vezes enquanto alguma anda, até ctx
// terminar.
func (s *Service) Watch(ctx context.Context, interval time.Duration) {
	for {
		moving, err := s.Round(ctx)
		if ctx.Err() != nil { // o desligamento não é falha
			return
		}
		s.meter.Routine(cp.RoutineUpkeep, err)
		if err != nil {
			s.log.WarnContext(ctx, "manutenção dos blueprints falhou", "erro", err)
		}
		next := interval
		if moving > 0 {
			next = min(interval, activeEvery)
		}
		timer := time.NewTimer(next)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		case <-s.woken:
			timer.Stop()
		}
	}
}

// wake adianta a próxima passada de Watch.
func (s *Service) wake() {
	select {
	case s.woken <- struct{}{}:
	default: // já há uma pedida
	}
}

// Round dá um passo em cada rodada e diz quantas andam: a que espera uma vaga, não.
func (s *Service) Round(ctx context.Context) (int, error) {
	untested := s.testUntested(ctx)
	runs, err := s.store.ActiveRuns(ctx)
	if err != nil {
		return 0, errors.Join(untested, err)
	}
	trials, err := s.sandboxes.Trials(ctx)
	if err != nil {
		return len(runs), errors.Join(untested, err)
	}
	errs := []error{untested}
	for _, run := range runs {
		mine := slices.IndexFunc(trials, func(sb cp.Sandbox) bool { return sb.TrialRun() == run.ID })
		var trial *cp.Sandbox
		if mine >= 0 {
			trial = &trials[mine]
		}
		if err := s.advance(ctx, run, trial); err != nil {
			errs = append(errs, fmt.Errorf("blueprint %s: %w", run.BlueprintID, err))
		}
	}
	errs = append(errs, s.refreshDue(ctx, runs), s.dropOldWorkspaces(ctx))
	// Uma rodada que acabou, aqui ou por um cancelamento, não deixa a sandbox dela.
	active, err := s.store.ActiveRuns(ctx)
	if err != nil {
		return len(runs), errors.Join(append(errs, err)...)
	}
	for _, sb := range trials {
		if !slices.ContainsFunc(active, func(r cp.BlueprintRun) bool { return r.ID == sb.TrialRun() }) {
			errs = append(errs, s.sandboxes.DropLocked(ctx, sb))
		}
	}
	waiting := 0
	for _, r := range active {
		if r.State == cp.RunWaiting {
			waiting++
		}
	}
	return len(active) - waiting, errors.Join(append(errs, s.measure(ctx, waiting))...)
}

func (s *Service) measure(ctx context.Context, waiting int) error {
	list, err := s.store.ListUpkeep(ctx)
	if err != nil {
		return err
	}
	paused := 0
	for _, u := range list {
		if u.PausedReason != "" {
			paused++
		}
	}
	s.meter.BlueprintUpkeep(waiting, paused)
	return nil
}

// testUntested abre uma rodada para a versão que precisa de um teste e não tem nenhuma,
// como a que uma exceção liberou depois de a rodada dela terminar.
func (s *Service) testUntested(ctx context.Context) error {
	untested, err := s.store.UntestedVersions(ctx)
	if err != nil {
		return err
	}
	var errs []error
	for _, v := range untested {
		run, ok, err := s.lastRunOf(ctx, v)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if !ok { // não se sabe de quem é a conta, ou já há uma mais nova
			_, err = s.store.SetVersionStatus(ctx, v.BlueprintID, v.Version, cp.VersionTesting, cp.VersionRejected)
			errs = append(errs, err)
			continue
		}
		again := cp.BlueprintRun{
			ID: ids.New("run-"), BlueprintID: v.BlueprintID, Kind: run.Kind, Reason: run.Reason, FixDigest: run.FixDigest, State: cp.RunWaiting, Version: v.Version,
			ResponsibleID: run.ResponsibleID, RepoURL: run.RepoURL, RepoBranch: run.RepoBranch, ConnectionID: run.ConnectionID, CreatedAt: s.now().UTC(),
		}
		if err := s.store.StartRun(ctx, again, nil); !errors.Is(err, cp.ErrConflict) {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// lastRunOf é a última rodada da versão, se ela ainda é a mais nova do blueprint.
func (s *Service) lastRunOf(ctx context.Context, v cp.BlueprintVersion) (cp.BlueprintRun, bool, error) {
	versions, err := s.store.ListBlueprintVersions(ctx, v.BlueprintID)
	if err != nil {
		return cp.BlueprintRun{}, false, err
	}
	runs, err := s.store.ListRuns(ctx, v.BlueprintID)
	if err != nil || versions[0].Version != v.Version {
		return cp.BlueprintRun{}, false, err
	}
	i := slices.IndexFunc(runs, func(r cp.BlueprintRun) bool { return r.Version == v.Version })
	if i < 0 {
		return cp.BlueprintRun{}, false, nil
	}
	return runs[i], true, nil
}

// subject é o que uma rodada confere.
type subject struct {
	blueprint cp.Blueprint // com a versão aplicada
	version   cp.BlueprintVersion
	current   int // a versão em vigor
}

// subjectOf lê a versão da rodada; false se ela, ou o blueprint, não existe mais.
func (s *Service) subjectOf(ctx context.Context, run cp.BlueprintRun) (subject, bool, error) {
	b, err := s.original(ctx, run.BlueprintID)
	if errors.Is(err, cp.ErrNotFound) {
		return subject{}, false, nil
	}
	if err != nil {
		return subject{}, false, err
	}
	versions, err := s.store.ListBlueprintVersions(ctx, run.BlueprintID)
	if err != nil {
		return subject{}, false, err
	}
	out := subject{blueprint: b, version: cp.BlueprintVersion{BlueprintID: b.ID, Status: cp.VersionReady}}
	if i := slices.IndexFunc(versions, func(v cp.BlueprintVersion) bool { return v.Status == cp.VersionReady }); i >= 0 {
		out.current = versions[i].Version
	}
	if run.Version == 0 {
		return out, true, nil
	}
	i := slices.IndexFunc(versions, func(v cp.BlueprintVersion) bool { return v.Version == run.Version })
	if i < 0 {
		return subject{}, false, nil
	}
	out.version = versions[i]
	out.blueprint, err = applyVersion(b, versions[i])
	return out, true, err
}

// advance leva a rodada até onde dá agora.
func (s *Service) advance(ctx context.Context, run cp.BlueprintRun, trial *cp.Sandbox) error {
	about, found, err := s.subjectOf(ctx, run)
	if err != nil {
		return err
	}
	if !found {
		return s.finish(ctx, run, about, outcome{state: cp.RunCanceled, reason: "a versão não existe mais"})
	}
	if canceled, err := s.cancelUnlent(ctx, run, about.version); err != nil || canceled {
		return err
	}
	switch about.version.Status {
	case cp.VersionBuilding:
		return s.move(ctx, run, cp.RunBuilding, "")
	case cp.VersionScanning:
		return s.move(ctx, run, cp.RunScanning, "")
	case cp.VersionFailed:
		return s.finish(ctx, run, about, outcome{state: cp.RunFailed, step: cp.StepBuild, reason: "a imagem não foi construída"})
	case cp.VersionBlocked:
		return s.finish(ctx, run, about, outcome{state: cp.RunFailed, step: cp.StepScan, reason: "as regras impediram a imagem"})
	case cp.VersionRejected:
		return s.finish(ctx, run, about, outcome{state: cp.RunCanceled, reason: "a versão já foi recusada"})
	}
	return s.try(ctx, run, about, trial)
}

// move grava o andamento; a rodada que mudou no meio fica para a próxima passada.
func (s *Service) move(ctx context.Context, run cp.BlueprintRun, state, sandboxID string) error {
	if run.State == state && run.SandboxID == sandboxID {
		return nil
	}
	from := run.State
	if state != from {
		run.State, run.StateAt, run.Error = state, s.now().UTC(), ""
	}
	run.SandboxID = sandboxID
	_, err := s.store.MoveRun(ctx, run, from)
	return err
}

// try abre a sandbox de teste, espera por ela e lê o resultado.
func (s *Service) try(ctx context.Context, run cp.BlueprintRun, about subject, trial *cp.Sandbox) error {
	fail := func(reason, log string) error {
		return s.finish(ctx, run, about, outcome{state: cp.RunFailed, step: cp.StepTest, reason: reason, log: log})
	}
	if trial == nil {
		return s.openTrial(ctx, run, about, fail)
	}
	if run.State == cp.RunSaving {
		return s.save(ctx, run, about, *trial)
	}
	if run.State != cp.RunTesting && trial.State != cp.StateDeleting {
		return s.move(ctx, run, cp.RunTesting, trial.ID) // um reinício no meio não a tinha anotado
	}
	switch trial.State {
	case cp.StateDeleting: // cedeu a vaga: quando sair, a rodada espera outra
		return s.move(ctx, run, cp.RunWaiting, "")
	case cp.StateFailed, cp.StateSuspended:
		return s.again(ctx, run, *trial, fail)
	}
	if s.now().Sub(trial.CreatedAt) > trialLimit {
		return fail(fmt.Sprintf("o teste passou de %d minutos", int(trialLimit.Minutes())), "")
	}
	if trial.State != cp.StateRunning {
		return nil
	}
	result, ready, err := s.sandboxes.TrialResult(ctx, trial.ID)
	switch {
	case errors.Is(err, cp.ErrTrialUnsupported):
		return fail(err.Error(), "")
	case err != nil:
		s.log.WarnContext(ctx, "a sandbox de teste não respondeu", "sandbox", trial.ID, "erro", err)
		return nil // o prazo do teste cobre
	case !ready || !result.Done:
		return nil
	}
	// Quem responde é a imagem de quem edita o blueprint: só passa o que se reconhece.
	done := outcome{state: cp.RunDone, log: result.Output[max(0, len(result.Output)-protocol.MaxTrialOutput):]}
	if commitPattern.MatchString(result.Commit) {
		done.commit = result.Commit
	}
	if !slices.Contains(about.blueprint.Checks, result.Command) {
		result.Command = ""
	}
	if !result.Passed {
		done.state, done.step, done.reason = cp.RunFailed, cp.StepTest, failure(result)
		if result.Error != "" {
			done.log = cleanLog([]byte(result.Error + "\n\n" + result.Output))
		}
	}
	if run.Kind == cp.RunWorkspace && !result.Updated {
		if result.Passed { // o agentd não conhece o recurso: o código pode ser o antigo
			return fail(cp.ErrTrialUnsupported.Error(), "")
		}
		if result.Step == protocol.TrialPrepare {
			done.reason = "o workspace salvo não recebeu o código novo; a saída diz por quê"
		}
	}
	if run.Kind == cp.RunWorkspace && result.Passed {
		run.Commit, run.Log = done.commit, cleanLog([]byte(done.log))
		return s.move(ctx, run, cp.RunSaving, trial.ID)
	}
	return s.finish(ctx, run, about, done)
}

// again troca a sandbox de teste que caiu, até maxAttempts.
func (s *Service) again(ctx context.Context, run cp.BlueprintRun, trial cp.Sandbox, fail func(reason, log string) error) error {
	if err := s.sandboxes.DropLocked(ctx, trial); err != nil {
		return err
	}
	if run.Kind == cp.RunWorkspace && strings.Contains(trial.LastError, provider.ErrNoSpace.Error()) { // tentar de novo não o abre
		return fail("não há espaço em disco para o teste e a cópia nova do workspace", "")
	}
	if run.Attempts++; run.Attempts >= maxAttempts {
		return fail("a sandbox de teste caiu antes de responder", trial.LastError)
	}
	return s.move(ctx, run, cp.RunWaiting, "")
}

var commitPattern = regexp.MustCompile(`^([0-9a-f]{40}|[0-9a-f]{64})$`)

// failure diz por que o teste não passou. A saída fica à parte, para quem edita.
func failure(r protocol.Trial) string {
	switch {
	case r.Step == protocol.TrialPrepare:
		return "a preparação da sandbox não terminou"
	case r.TimedOut:
		return fmt.Sprintf("`%s` passou do prazo dos comandos", r.Command)
	case r.Command == "" || r.ExitCode < 0:
		return "os comandos do teste não puderam rodar"
	}
	return fmt.Sprintf("`%s` terminou com o código %d", r.Command, r.ExitCode)
}

func (s *Service) openTrial(ctx context.Context, run cp.BlueprintRun, about subject, fail func(reason, log string) error) error {
	if run.State != cp.RunWaiting {
		if err := s.move(ctx, run, cp.RunWaiting, ""); err != nil {
			return err
		}
		run.State, run.StateAt, run.SandboxID, run.Error = cp.RunWaiting, s.now().UTC(), "", ""
	}
	user, err := s.store.GetUser(ctx, run.ResponsibleID)
	if errors.Is(err, cp.ErrNotFound) {
		return fail("quem emprestaria a conta não está mais na plataforma", "")
	}
	if err != nil {
		return err
	}
	req := cp.Trial{RunID: run.ID, User: user, Blueprint: about.blueprint, RepoURL: run.RepoURL, Branch: run.RepoBranch, ConnectionID: run.ConnectionID, Saves: run.Kind == cp.RunWorkspace}
	sb, err := s.sandboxes.StartTrial(ctx, req)
	switch {
	case cp.NoRoom(err):
		return s.keepWaiting(ctx, run, about, err)
	case refused(err): // o motivo pode citar o repositório, que só quem edita vê
		return fail("a conta ou as regras não deixaram abrir a sandbox de teste", err.Error())
	case err != nil:
		return err
	}
	if run.StartedAt == nil {
		now := s.now().UTC()
		run.StartedAt = &now
	}
	return s.move(ctx, run, cp.RunTesting, sb.ID)
}

// waitText diz o que o teste espera.
func waitText(held error) string {
	if budget, ok := errors.AsType[*cp.TeamBudgetError](held); ok {
		return "o orçamento do time, que volta em " + budget.ReturnsText()
	}
	if _, ok := errors.AsType[*cp.TeamRunningLimitError](held); ok {
		return "uma vaga entre as sandboxes ligadas do time"
	}
	return "uma vaga entre as sandboxes de quem empresta a conta"
}

const waitedLong = ", há mais de 24 horas"

// keepWaiting guarda o que o teste espera. A falta de lugar não é uma falha da versão: ela
// espera o tempo que for, e as pessoas ficam sabendo uma vez, depois de um dia.
func (s *Service) keepWaiting(ctx context.Context, run cp.BlueprintRun, about subject, held error) error {
	told := strings.HasSuffix(run.Error, waitedLong)
	long := told || s.now().Sub(run.StateAt) > longWait
	text := waitText(held)
	if long {
		text += waitedLong
	}
	if text == run.Error {
		return nil
	}
	run.Error = text
	moved, err := s.store.MoveRun(ctx, run, run.State)
	if err != nil || !moved || told || !long {
		return err
	}
	s.tell(s.ownerOf(ctx, run, about.blueprint), run.ResponsibleID, about.blueprint.Name, fmt.Sprintf("o teste da %s espera %s. Ele começa sozinho, e dá para cancelá-lo no blueprint.", versionText(run.Version), text))
	return nil
}

func versionText(version int) string {
	if version == 0 {
		return "versão original"
	}
	return "versão " + strconv.Itoa(version)
}

// refused diz se tentar de novo daria no mesmo: quem empresta a conta, as regras ou o
// blueprint não deixam. O resto é uma falha da plataforma, que passa.
func refused(err error) bool {
	var image *cp.ImageError
	var account *cp.AccountMissingError
	return errors.As(err, &image) || errors.As(err, &account) || cp.RepoDenied(err) ||
		errors.Is(err, cp.ErrForbidden) || errors.Is(err, cp.ErrInvalidInput) || errors.Is(err, cp.ErrNotFound) || errors.Is(err, cp.ErrNotInTeam)
}

// outcome é como uma rodada termina.
type outcome struct {
	state, step, reason, commit, log string
	// version é a situação nova da versão; vazio, decide-se pelo estado.
	version, note string
	// workspace é o volume que passa a valer com a versão.
	workspace string
}

// finish encerra a rodada: a versão que passou no teste vale, e a que falhou fica de fora.
func (s *Service) finish(ctx context.Context, run cp.BlueprintRun, about subject, done outcome) error {
	_, err := s.settle(ctx, run, about, done)
	return err
}

// settle é finish, e diz se foi ela que encerrou: outra pode ter chegado antes.
func (s *Service) settle(ctx context.Context, run cp.BlueprintRun, about subject, done outcome) (bool, error) {
	now := s.now().UTC()
	done.reason, done.log = cleanLog([]byte(done.reason)), cleanLog([]byte(done.log))
	end := cp.RunEnd{Version: done.version, Note: done.note, Workspace: done.workspace}
	if done.version == "" && about.version.Status == cp.VersionTesting {
		if end.Version = cp.VersionRejected; done.state == cp.RunDone {
			end.Version = cp.VersionReady
			if run.Reason == cp.RunByEdit {
				end.Approved = sourceOf(about.version)
			}
		}
	}
	run.State, run.FinishedAt, run.Commit, run.Error, run.Log = done.state, &now, done.commit, done.reason, done.log
	owner := s.ownerOf(ctx, run, about.blueprint)
	end.Facts = runFacts(run, about.blueprint, owner, done.step)
	finished, err := s.store.FinishRun(ctx, run, end)
	if err != nil || !finished {
		return false, err
	}
	s.meter.BlueprintRun(run.Kind, run.Reason, run.State, now.Sub(run.CreatedAt))
	switch run.State {
	case cp.RunFailed:
		s.tellFailure(ctx, run, about, done, owner)
		if automatic(run) {
			s.pauseIfFailing(ctx, about.blueprint)
		}
	case cp.RunDone:
		if end.Version == cp.VersionReady {
			s.published(ctx, run)
		}
	}
	return true, nil
}

// pauseIfFailing para as atualizações que só falham. Se não der agora, a próxima confere.
func (s *Service) pauseIfFailing(ctx context.Context, b cp.Blueprint) {
	u, err := s.store.Upkeep(ctx, b.ID)
	if err == nil {
		var failing bool
		if failing, err = s.failing(ctx, u); failing {
			err = s.pause(ctx, u, b, PausedFailures)
		}
	}
	if err != nil {
		s.log.WarnContext(ctx, "não foi possível parar a manutenção que só falha", "blueprint", b.ID, "erro", err)
	}
}

// published cuida do que muda quando uma versão testada passa a valer.
func (s *Service) published(ctx context.Context, run cp.BlueprintRun) {
	versions, err := s.store.ListBlueprintVersions(ctx, run.BlueprintID)
	if err != nil {
		s.log.WarnContext(ctx, "imagens antigas não verificadas", "blueprint", run.BlueprintID, "erro", err)
		return
	}
	s.pruneImages(ctx, versions)
	s.pruneVersions(ctx, versions)
}

// pruneVersions apaga as versões automáticas que saíram do histórico da tela. A que ainda
// segura uma imagem em uso fica: é por ela que a imagem é achada depois.
func (s *Service) pruneVersions(ctx context.Context, versions []cp.BlueprintVersion) {
	current, _ := inForce(versions)
	var gone []int
	for _, v := range versions[min(len(versions), maxVersionsShown):] {
		if !v.Automatic || v.Version >= current.Version {
			continue
		}
		if v.Dockerfile != "" && s.sandboxes.Images().Discard(ctx, []string{v.Image})[0] != nil {
			continue
		}
		gone = append(gone, v.Version)
	}
	if len(gone) == 0 {
		return
	}
	if err := s.store.DeleteAutomaticVersions(ctx, current.BlueprintID, gone); err != nil {
		s.log.WarnContext(ctx, "versões automáticas antigas não apagadas", "blueprint", current.BlueprintID, "erro", err)
	}
}

// ownerOf é de quem é o evento da rodada: quem fez o blueprint ou, no catálogo, quem
// empresta a conta. Vazio, a pessoa saiu, e não há evento.
func (s *Service) ownerOf(ctx context.Context, run cp.BlueprintRun, b cp.Blueprint) string {
	owner := run.ResponsibleID
	if b.Source == cp.BlueprintSnapshot && b.CreatedBy != "" {
		owner = b.CreatedBy
	}
	if _, err := s.store.GetUser(ctx, owner); err != nil {
		return ""
	}
	return owner
}

// runFacts são os eventos de uma rodada que terminou. O teste pedido da versão em vigor
// não muda nada, e não conta.
func runFacts(run cp.BlueprintRun, b cp.Blueprint, owner, step string) []cp.Fact {
	typ, ok := map[string]cp.EventType{cp.RunDone: cp.EventBlueprintUpdated, cp.RunFailed: cp.EventBlueprintUpdateFailed}[run.State]
	if !ok || owner == "" || run.Kind == cp.RunTest && run.Reason == cp.RunByHand {
		return nil
	}
	return []cp.Fact{{Type: typ, OwnerID: owner, TeamID: b.TeamID, Reason: run.Reason, Blueprint: cp.EventBlueprint{ID: b.ID, Version: run.Version, Step: step}}}
}

// tellFailure conta a falha a quem fez o blueprint e a quem empresta a conta, uma vez por
// rodada. O aviso não leva a saída.
func (s *Service) tellFailure(ctx context.Context, run cp.BlueprintRun, about subject, done outcome, owner string) {
	version := versionText(run.Version)
	s.sandboxes.Audit(ctx, platform, "blueprint.test_failed", run.BlueprintID, version+": "+done.reason+s.lentBy(ctx, run.ResponsibleID))
	text := fmt.Sprintf("a %s não passou no teste: %s.", version, done.reason)
	switch done.step {
	case cp.StepBuild:
		text = fmt.Sprintf("a imagem da %s não foi construída.", version)
	case cp.StepScan:
		text = fmt.Sprintf("as regras impediram a imagem da %s.", version)
	case cp.StepSave:
		text = fmt.Sprintf("a %s passou no teste, mas o workspace não foi salvo: %s.", version, done.reason)
	}
	switch {
	case about.current == run.Version:
	case about.current == 0:
		text += " A original continua valendo."
	default:
		text += fmt.Sprintf(" A versão %d continua valendo.", about.current)
	}
	s.tell(owner, run.ResponsibleID, about.blueprint.Name, text)
}

// tell avisa as duas pessoas, ou uma só, se é a mesma.
func (s *Service) tell(owner, responsible, name, text string) {
	s.sandboxes.NotifyBlueprint(responsible, name, text)
	if owner != responsible {
		s.sandboxes.NotifyBlueprint(owner, name, text)
	}
}

// lentBy cita na auditoria de quem são a conta e a vaga.
func (s *Service) lentBy(ctx context.Context, userID string) string {
	user, err := s.store.GetUser(ctx, userID)
	if err != nil {
		return ""
	}
	return ", com a conta de " + user.Name
}

// activeRun é a rodada em curso do blueprint; nil, se não há.
func (s *Service) activeRun(ctx context.Context, id string) (*cp.BlueprintRun, error) {
	runs, err := s.store.ListRuns(ctx, id)
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(runs, func(r cp.BlueprintRun) bool { return r.FinishedAt == nil })
	if i < 0 {
		return nil, nil
	}
	return &runs[i], nil
}

// makeWay cancela a rodada que ninguém espera (a automática e o teste avulso) para uma
// mudança que uma pessoa está fazendo. A de uma edição não sai sozinha.
func (s *Service) makeWay(ctx context.Context, id string) error {
	run, err := s.activeRun(ctx, id)
	if err != nil || run == nil {
		return err
	}
	if run.Kind == cp.RunTest && run.Reason == cp.RunByEdit {
		return nil // latestVersion diz o que falta terminar
	}
	return s.cancel(ctx, *run, overriddenRun)
}

// cancel encerra a rodada, a construção e a sandbox dela.
func (s *Service) cancel(ctx context.Context, run cp.BlueprintRun, reason string) error {
	about, found, err := s.subjectOf(ctx, run)
	if err != nil {
		return err
	}
	done := outcome{state: cp.RunCanceled, reason: reason}
	if found && (about.version.Status == cp.VersionBuilding || about.version.Status == cp.VersionScanning) {
		done.version, done.note = cp.VersionFailed, canceledNote
	}
	if found && about.version.Automatic && about.version.Status == cp.VersionTesting {
		done.version, done.note = cp.VersionFailed, canceledNote // ninguém tem o que corrigir nela
	}
	if err := s.finish(ctx, run, about, done); err != nil {
		return err
	}
	s.builds.stop(about.version.Image) // depois de gravar: o que ela disser já não vale
	s.builds.stop(run.ID)
	s.wake() // a próxima passada apaga a sandbox
	return nil
}

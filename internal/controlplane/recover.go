package controlplane

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"remote-agents/internal/controlplane/provider"
)

// Este arquivo refaz a sandbox cujo container foi removido por fora da
// plataforma. O trabalho da pessoa está nos volumes: nada aqui os cria por
// engano nem escreve por cima deles.

// Loss é o que se perdeu com o container de uma sandbox.
type Loss string

const (
	LossContainer Loss = "container" // só o container: dá para recuperar tudo o que é guardado
	LossHome      Loss = "home"      // o código ficou, mas as conversas não
	LossWorkspace Loss = "workspace" // o código também: não há o que recuperar
)

// lossMark diz qual foi a perda, no começo de LastError: é por ele que markedLoss
// a reconhece, então nenhum pode ser o começo de outro.
var lossMark = map[Loss]string{
	LossContainer: "O ambiente desta sandbox foi removido por fora da plataforma.",
	LossHome:      "O ambiente e as conversas desta sandbox foram removidos por fora da plataforma.",
	LossWorkspace: "A plataforma não acha mais o ambiente nem o código desta sandbox.",
}

// accessMark ocupa o lugar de lossMark[LossContainer] quando foi a plataforma que
// retirou o container, porque ele tinha perdido o acesso.
const accessMark = "O ambiente desta sandbox perdeu o acesso à plataforma e está sendo trocado."

// lossAdvice é o que ficou e o que fazer. Só vale para volumes já conferidos.
var lossAdvice = map[Loss]string{
	LossContainer: "O código e as conversas ficam guardados à parte: retome-a para recriar o ambiente.",
	LossHome:      "O código continua guardado: retome-a para recriar o ambiente.",
	LossWorkspace: "Antes de apagá-la, confira com quem administra a plataforma: eles podem estar em outra máquina ou em outro Docker.",
}

// remakingText fica em LastError desde que a recriação começa até dar certo.
const remakingText = " A recriação começou e não terminou"

// remaking diz se uma recriação já começou: o container e a home que existem
// podem ser dela, e não os originais.
func remaking(sb Sandbox) bool { return strings.Contains(sb.LastError, remakingText) }

// homeText acompanha a perda do workspace quando a home já tinha se perdido e
// sido refeita: a que existe pode ser a nova, vazia.
const homeText = " As conversas já tinham se perdido antes."

// remadeHome diz se a home que existe pode ser a que uma recriação fez.
func remadeHome(sb Sandbox) bool {
	return markedLoss(sb) == LossHome && remaking(sb) || strings.Contains(sb.LastError, homeText)
}

// VolumeInDoubt diz se não se sabe se o workspace guardado é o original. Vale até
// ela voltar a ligar, e retomá-la é decisão de uma pessoa, que pode conferi-lo.
func VolumeInDoubt(sb Sandbox) bool {
	return strings.Contains(sb.LastError, provider.VolumeDoubtText)
}

// errUnknownLoss é não saber o que ficou da sandbox.
var errUnknownLoss = errors.New("o ambiente não existe, e não deu para saber o que ficou dele")

// unsureVolumes diz se err desmente que os volumes estão guardados.
func unsureVolumes(err error) bool {
	return errors.Is(err, provider.ErrRemoving) || errors.Is(err, provider.ErrVolumeDoubt) || errors.Is(err, errUnknownLoss)
}

// LossError é a falha de uma sandbox que não existe mais no provider.
type LossError struct {
	Loss Loss
	// Cause é por que ela não foi refeita; nil se ainda não se tentou.
	Cause error
	// Remaking diz que a recriação já tinha começado.
	Remaking bool
	// Access diz que o container saiu por ter perdido o acesso.
	Access bool
	// Home diz, sem o workspace, que a home já tinha sido refeita.
	Home bool
	// Doubt diz que não se sabe se o workspace é o original.
	Doubt bool
	// Replaced é o volume que há no lugar do workspace perdido, se há um.
	Replaced string
}

// replacedText acompanha a perda do workspace quando há outro volume no lugar: ele
// nasceu vazio, mas alguém pode ter restaurado uma cópia nele.
const replacedText = " nasceu vazio no lugar do original, e a plataforma não o usa. Se alguém restaurou algo nele, copie-o antes para outro lugar: apagar a sandbox leva o que houver no volume."

// withReplaced põe em e, a perda do workspace de sb, o volume que há no lugar dele.
func (s *Service) withReplaced(ctx context.Context, sb Sandbox, e *LossError) *LossError {
	if e.Loss == LossWorkspace {
		e.Replaced = ""
		ctx, cancel := context.WithTimeout(ctx, lostTimeout)
		defer cancel()
		if _, err := s.prov.VolumeExists(ctx, WorkspaceVolume(sb.ID)); errors.Is(err, provider.ErrVolumeReplaced) {
			e.Replaced = WorkspaceVolume(sb.ID)
		}
	}
	return e
}

// newLossError é a perda de sb com o que já se sabia dela, que a tentativa de agora
// não desfaz.
func newLossError(sb Sandbox, loss Loss, cause error) *LossError {
	e := &LossError{Loss: loss, Cause: cause, Remaking: remaking(sb), Access: markedAccess(sb)}
	if loss == LossWorkspace {
		e.Home = remadeHome(sb)
		if strings.Contains(sb.LastError, replacedText) {
			e.Replaced = WorkspaceVolume(sb.ID)
		}
		return e // sem o volume, não há dúvida sobre ele
	}
	e.Remaking = e.Remaking || loss == LossHome && remadeHome(sb)
	e.Doubt = VolumeInDoubt(sb)
	return e
}

func (e *LossError) mark() string {
	if e.Access && e.Loss == LossContainer {
		return accessMark
	}
	return lossMark[e.Loss]
}

func (e *LossError) Error() string {
	text, tried, doubt := e.mark()+" "+lossAdvice[e.Loss], " A última tentativa falhou", ""
	// Com o Docker proibido, retomar de novo só repete a recusa: ela diz o que fazer.
	if _, gained := errors.AsType[*DockerGainedError](e.Cause); gained || e.Doubt || unsureVolumes(e.Cause) {
		text = e.mark()
	}
	if e.Home {
		text += homeText
	}
	if e.Replaced != "" {
		text += " O volume " + e.Replaced + replacedText
	}
	if e.Doubt && !errors.Is(e.Cause, provider.ErrVolumeDoubt) {
		doubt = " Atenção: " + provider.ErrVolumeDoubt.Error() + "."
	}
	if e.Cause == nil {
		return text + doubt
	}
	if e.Remaking {
		tried = remakingText
	}
	text += tried + ": " + e.Cause.Error()
	if doubt != "" {
		text += "." + doubt
	}
	return text
}

func (e *LossError) Unwrap() error {
	if e.Cause == nil {
		return provider.ErrNotFound
	}
	return e.Cause
}

// LossOf diz o que se perdeu com a sandbox; vazio se ela não está perdida.
func LossOf(sb Sandbox) Loss {
	if sb.State != StateFailed {
		return ""
	}
	return markedLoss(sb)
}

// markedLoss é a perda registrada na sandbox, que continua lá até a recuperação
// dar certo.
func markedLoss(sb Sandbox) Loss {
	if markedAccess(sb) {
		return LossContainer
	}
	for loss, text := range lossMark {
		if strings.HasPrefix(sb.LastError, text) {
			return loss
		}
	}
	return ""
}

func markedAccess(sb Sandbox) bool { return strings.HasPrefix(sb.LastError, accessMark) }

// findLoss confere quais volumes da sandbox sem container ainda existem.
func (s *Service) findLoss(ctx context.Context, sb Sandbox) (Loss, error) {
	workspace, err := s.prov.VolumeExists(ctx, WorkspaceVolume(sb.ID))
	if err != nil && !errors.Is(err, provider.ErrVolumeReplaced) {
		return "", fmt.Errorf("conferindo o workspace: %w", err)
	}
	if !workspace {
		return LossWorkspace, nil
	}
	home, err := s.prov.VolumeExists(ctx, HomeVolume(sb.ID))
	if err != nil {
		return "", fmt.Errorf("conferindo as conversas: %w", err)
	}
	if !home {
		return LossHome, nil
	}
	return LossContainer, nil
}

// gone diz se a sandbox não existe mais no provider. Uma operação também devolve
// ErrNotFound quando falta outra coisa, como a rede dela.
func (s *Service) gone(ctx context.Context, sb Sandbox) bool {
	_, err := s.prov.Stopped(ctx, sb.ProviderRef)
	return errors.Is(err, provider.ErrNotFound)
}

// explainStop troca a falha de parar um container que não existe mais pelo que
// se perdeu com ele.
func (s *Service) explainStop(ctx context.Context, sb Sandbox, err error) error {
	if !errors.Is(err, provider.ErrNotFound) {
		return err
	}
	loss, lossErr := s.findLoss(ctx, sb)
	if lossErr != nil {
		return errors.Join(err, lossErr)
	}
	s.Decided(ctx, DecisionLost, "sandbox.lost", sb.ID, "perdido="+string(loss))
	return s.withReplaced(ctx, sb, &LossError{Loss: loss})
}

// outcome é o que uma operação que deu certo deixa na sandbox.
type outcome struct {
	ref  string // a referência nova; vazia, a de antes
	note string // o que a pessoa precisa saber, em LastError
	// refused diz que a operação foi recusada antes de mexer em qualquer coisa: a
	// sandbox volta a ficar suspensa, em vez de falhar.
	refused bool
}

// recoveredNote é o que a pessoa lê na sandbox recuperada.
func recoveredNote(loss Loss) string {
	switch loss {
	case "", LossWorkspace: // o que não tinha volta e reapareceu não foi recriado
		return ""
	case LossHome:
		return "O ambiente foi recriado: as conversas anteriores e o que estava instalado fora do workspace se perderam."
	}
	return "O ambiente foi recriado: o que estava instalado fora do workspace se perdeu."
}

// startedNote é a de quem ligou sem ser refeita agora: só há o que avisar se o
// container é de uma tentativa anterior, e não o original que reapareceu.
func startedNote(sb Sandbox) string {
	if remadeHome(sb) {
		return recoveredNote(LossHome)
	}
	if !remaking(sb) {
		return ""
	}
	return recoveredNote(markedLoss(sb))
}

// keepLoss não deixa a falha err apagar o que já se sabia de sb: a perda
// registrada e a dúvida sobre o volume.
func keepLoss(sb Sandbox, err error) error {
	var loss *LossError
	if err == nil || errors.As(err, &loss) {
		return err
	}
	if marked := markedLoss(sb); marked != "" {
		return newLossError(sb, marked, err)
	}
	if VolumeInDoubt(sb) && !errors.Is(err, provider.ErrVolumeDoubt) {
		return fmt.Errorf("%w. Atenção: %w", err, provider.ErrVolumeDoubt)
	}
	return err
}

// turnOn liga a sandbox que já existiu ou, se ela sumiu, a refaz.
func (s *Service) turnOn(ctx context.Context, user, owner User, sb Sandbox, size provider.Size) (outcome, error) {
	err := s.prov.Start(ctx, sb.ProviderRef, size)
	if err == nil {
		return outcome{note: startedNote(sb)}, nil
	}
	if errors.Is(err, provider.ErrNotFound) && s.gone(ctx, sb) {
		return s.recreate(ctx, user, owner, sb)
	}
	// No Kubernetes, o StatefulSet pode ter ficado sem os volumes dele: o pod
	// espera por eles até o prazo acabar.
	loss, lossErr := s.findLoss(ctx, sb)
	switch {
	case errors.Is(lossErr, provider.ErrRemoving):
		return outcome{}, lossErr
	case lossErr == nil && loss == LossWorkspace:
		return outcome{}, s.withReplaced(ctx, sb, newLossError(sb, loss, nil))
	case lossErr == nil && loss == LossHome:
		// A credencial de agora foi com a home, e a do container é a primeira.
		return s.remake(ctx, user, owner, sb, true, "")
	}
	return outcome{}, err
}

// recreate refaz a sandbox sobre os volumes que ficaram, com o blueprint, os
// recursos e os segredos de agora. user é quem pediu, e owner, o dono.
func (s *Service) recreate(ctx context.Context, user, owner User, sb Sandbox) (outcome, error) {
	return s.remake(ctx, user, owner, sb, false, "")
}

// replace refaz a sandbox cujo container não consegue mais entrar na
// plataforma: o que ele tem no ambiente não serve, e só outro recebe credencial
// nova. O container só sai depois de se saber que dá para refazê-lo.
func (s *Service) replace(ctx context.Context, user, owner User, sb Sandbox) (outcome, error) {
	return s.remake(ctx, user, owner, sb, true, replacedNote)
}

// remake é a recriação. discard retira antes o container que existe, e why é o
// motivo, para a pessoa, se não foi uma perda.
func (s *Service) remake(ctx context.Context, user, owner User, sb Sandbox, discard bool, why string) (outcome, error) {
	loss, err := s.findLoss(ctx, sb)
	if err != nil {
		return outcome{}, fmt.Errorf("%w: %w", errUnknownLoss, err)
	}
	if loss == LossWorkspace {
		return outcome{}, s.withReplaced(ctx, sb, newLossError(sb, loss, nil))
	}
	if markedLoss(sb) == LossHome || remadeHome(sb) {
		loss = LossHome // uma tentativa anterior pode ter criado a home, vazia
	}
	lost := func(err error) *LossError {
		e := newLossError(sb, loss, err)
		e.Access = e.Access || why != ""
		return e
	}
	failed := func(err error) error {
		e := lost(err)
		e.Remaking = true
		return e
	}
	noWorkspace := &LossError{Loss: LossWorkspace, Home: loss == LossHome}
	spec, err := s.recoverySpec(ctx, owner, sb)
	if err != nil {
		return outcome{}, lost(err)
	}
	// Registrada antes de criar qualquer coisa: a home nova, vazia, passaria pela
	// antiga se a plataforma parasse no meio.
	if err := s.store.UpdateSandbox(ctx, sb.ID, StateResuming, StateResuming, "", lost(nil).Error()+remakingText+"."); err != nil {
		return outcome{}, err
	}
	if discard {
		if err := s.discard(ctx, sb); err != nil {
			return outcome{}, failed(err)
		}
	}
	if err := s.identify(ctx, spec, discard); err != nil {
		return outcome{}, failed(err)
	}
	// Antes de criar: o agente pergunta pelas ferramentas assim que abre.
	if has := spec.Browser != ""; has != sb.Browser {
		if err := s.store.SetSandboxBrowser(ctx, sb.ID, has); err != nil {
			return outcome{}, failed(fmt.Errorf("guardando se a sandbox tem o navegador: %w", err))
		}
	}
	s.reserveResources(ctx, sb.ID, spec.CPUs, spec.MemoryMB)
	ref, err := s.recordDocker(ctx, spec, func() (string, error) { return s.prov.Recreate(ctx, spec) })
	if errors.Is(err, provider.ErrVolumeMissing) { // sumiu depois da conferência
		return outcome{}, s.withReplaced(ctx, sb, noWorkspace)
	}
	if err != nil {
		if now, lossErr := s.findLoss(ctx, sb); lossErr == nil && now == LossWorkspace {
			return outcome{ref: ref}, s.withReplaced(ctx, sb, noWorkspace)
		}
		return outcome{ref: ref}, failed(err)
	}
	detail, note := "perdido="+string(loss), recoveredNote(loss)
	if why != "" {
		detail, note = detail+" motivo=acesso", why+" "+note
	}
	s.Audit(ctx, user, "sandbox.recover", sb.ID, detail)
	s.meter.Decision(DecisionRecovered)
	return outcome{ref: ref, note: note}, nil
}

// recoverySpec é a de uma sandbox nova, sem nada que escreva no workspace.
func (s *Service) recoverySpec(ctx context.Context, owner User, sb Sandbox) (provider.Spec, error) {
	bp, err := s.blueprints.Choose(ctx, owner, sb.Blueprint, sb.RepoURL)
	if errors.Is(err, ErrInvalidInput) {
		return provider.Spec{}, fmt.Errorf("%w: o blueprint %q foi apagado, ou o dono da sandbox não pode mais usá-lo; quem administra a plataforma pode devolvê-lo", ErrInvalidInput, sb.Blueprint)
	}
	if err != nil {
		return provider.Spec{}, err
	}
	if bp.Docker && sb.Docker != nil && !*sb.Docker {
		p, err := s.PolicyFor(ctx, sb.TeamID)
		if err != nil {
			return provider.Spec{}, err
		}
		if docker := p.Sandbox.Docker; !docker.Value {
			return provider.Spec{}, &DockerGainedError{docker.Origin}
		}
	}
	// As falhas da imagem não prendem o trabalho que está no volume; a assinatura ainda
	// precisa conferir.
	spec, err := s.buildSpec(ctx, owner, sb, bp, false)
	if err != nil {
		return provider.Spec{}, err
	}
	spec.TemplateVolume = ""
	// Se ela se perdeu antes do primeiro início terminar, o agentd tomaria o
	// workspace por uma cópia do blueprint e trocaria o branch dele.
	spec.Env[MovedEnv] = sb.ID
	return spec, nil
}

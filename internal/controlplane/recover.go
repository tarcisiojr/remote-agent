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

// lossAdvice é o que ficou e o que fazer. Só vale para volumes já conferidos.
var lossAdvice = map[Loss]string{
	LossContainer: "O código e as conversas ficam guardados à parte: retome-a para recriar o ambiente.",
	LossHome:      "O código continua guardado: retome-a para recriar o ambiente.",
	LossWorkspace: "Antes de apagá-la, confira com quem administra a plataforma: eles podem estar em outra máquina ou em outro Docker.",
}

func lossText(loss Loss) string { return lossMark[loss] + " " + lossAdvice[loss] }

// remakingText fica em LastError desde que a recriação começa até dar certo.
const remakingText = " A recriação começou e não terminou"

// remaking diz se uma recriação já começou: o container e a home que existem
// podem ser dela, e não os originais.
func remaking(sb Sandbox) bool { return strings.Contains(sb.LastError, remakingText) }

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
}

func (e *LossError) Error() string {
	if e.Cause == nil {
		return lossText(e.Loss)
	}
	text, tried := lossText(e.Loss), " A última tentativa falhou"
	if unsureVolumes(e.Cause) {
		text = lossMark[e.Loss]
	}
	if e.Remaking {
		tried = remakingText
	}
	return text + tried + ": " + e.Cause.Error()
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
	for loss, text := range lossMark {
		if strings.HasPrefix(sb.LastError, text) {
			return loss
		}
	}
	return ""
}

// findLoss confere quais volumes da sandbox sem container ainda existem.
func (s *Service) findLoss(ctx context.Context, sb Sandbox) (Loss, error) {
	workspace, err := s.prov.VolumeExists(ctx, WorkspaceVolume(sb.ID))
	if err != nil {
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
	return &LossError{Loss: loss}
}

// outcome é o que uma operação que deu certo deixa na sandbox.
type outcome struct {
	ref  string // a referência nova; vazia, a de antes
	note string // o que a pessoa precisa saber, em LastError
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
	if !remaking(sb) {
		return ""
	}
	return recoveredNote(markedLoss(sb))
}

// turnOn liga a sandbox que já existiu ou, se ela sumiu, a refaz. Uma falha não
// apaga a perda que já estava registrada.
func (s *Service) turnOn(ctx context.Context, user, owner User, sb Sandbox, size provider.Size) (outcome, error) {
	done, err := s.startOrRecreate(ctx, user, owner, sb, size)
	var known *LossError
	if marked := markedLoss(sb); err != nil && marked != "" && !errors.As(err, &known) {
		err = &LossError{Loss: marked, Cause: err, Remaking: remaking(sb)}
	}
	return done, err
}

func (s *Service) startOrRecreate(ctx context.Context, user, owner User, sb Sandbox, size provider.Size) (outcome, error) {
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
		return outcome{}, &LossError{Loss: loss}
	case lossErr == nil && loss == LossHome:
		return s.recreate(ctx, user, owner, sb)
	}
	return outcome{}, err
}

// recreate refaz a sandbox sobre os volumes que ficaram, com o blueprint, os
// recursos e os segredos de agora. user é quem pediu, e owner, o dono.
func (s *Service) recreate(ctx context.Context, user, owner User, sb Sandbox) (outcome, error) {
	loss, err := s.findLoss(ctx, sb)
	if err != nil {
		return outcome{}, fmt.Errorf("%w: %w", errUnknownLoss, err)
	}
	if loss == LossWorkspace {
		return outcome{}, &LossError{Loss: loss}
	}
	if markedLoss(sb) == LossHome {
		loss = LossHome // uma tentativa anterior pode ter criado a home, vazia
	}
	spec, err := s.recoverySpec(ctx, owner, sb)
	if err != nil {
		return outcome{}, &LossError{Loss: loss, Cause: err, Remaking: remaking(sb)}
	}
	// Registrada antes de criar qualquer coisa: a home nova, vazia, passaria pela
	// antiga se a plataforma parasse no meio.
	if err := s.store.UpdateSandbox(ctx, sb.ID, StateResuming, StateResuming, "", lossText(loss)+remakingText+"."); err != nil {
		return outcome{}, err
	}
	ref, err := s.prov.Recreate(ctx, spec)
	if errors.Is(err, provider.ErrVolumeMissing) { // sumiu depois da conferência
		return outcome{}, &LossError{Loss: LossWorkspace}
	}
	if err != nil {
		if now, lossErr := s.findLoss(ctx, sb); lossErr == nil && now == LossWorkspace {
			return outcome{ref: ref}, &LossError{Loss: now}
		}
		return outcome{ref: ref}, &LossError{Loss: loss, Cause: err, Remaking: true}
	}
	s.Audit(ctx, user, "sandbox.recover", sb.ID, "perdido="+string(loss))
	s.meter.Decision(DecisionRecovered)
	return outcome{ref: ref, note: recoveredNote(loss)}, nil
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
	spec, err := s.buildSpec(ctx, owner, sb, bp)
	if err != nil {
		return provider.Spec{}, err
	}
	spec.TemplateVolume = ""
	// Se ela se perdeu antes do primeiro início terminar, o agentd tomaria o
	// workspace por uma cópia do blueprint e trocaria o branch dele.
	spec.Env[MovedEnv] = sb.ID
	return spec, nil
}

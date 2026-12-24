package sharing

import (
	"context"
	"errors"
	"sync"
)

// Este arquivo avisa quem está numa sessão de que ela está sendo gravada. O pacote
// recordings grava; aqui se sabe quem está vendo.

// UseRecordings diz como saber se uma sessão está sendo gravada agora. Chame antes de
// começar a atender.
func (s *Service) UseRecordings(active func(sandboxID, session string) bool) { s.recording = active }

func (s *Service) recorded(sandboxID, session string) bool {
	return s.recording != nil && s.recording(sandboxID, session)
}

// Listen diz como avisar esta pessoa da gravação, e avisa já se a sessão está sendo gravada.
// understands é a página dela dizer que mostra o aviso: uma aberta antes de a plataforma
// atualizar o ignoraria, e a pessoa veria a sessão sem saber. Chame antes de mostrar a tela, e
// só a mostre se não houver erro; ele é o Reason.
func (s *Service) Listen(w *Watch, understands bool, say func(on bool) error) error {
	w.telling.Lock()
	w.say, w.understands = say, understands
	w.telling.Unlock()
	// Depois de registrar: quem começa a gravar agora ou acha esta conexão, ou já aparece
	// aqui.
	return s.tell(w)
}

// tell leva à pessoa o estado de agora, se não é o que ela já tem. Um aviso por vez, e o
// estado se lê na vez: o que ficou preso numa conexão lenta não chega depois do seguinte
// dizendo o contrário.
func (s *Service) tell(w *Watch) error {
	w.telling.Lock()
	defer w.telling.Unlock()
	on := s.recorded(w.SandboxID, w.Session)
	if w.say == nil || on == w.told { // sem say, ainda não vê nada: Listen avisa
		return nil
	}
	if on && !w.understands {
		return OldPage
	}
	if err := w.say(on); err != nil {
		if on {
			return NotTold
		}
		return nil
	}
	w.told = on
	return nil
}

// TellRecording avisa todos os que estão na sessão, vendo ou conduzindo, se ela está sendo
// gravada. Quem não recebe o aviso do começo é desconectado antes de ela voltar.
func (s *Service) TellRecording(_ context.Context, sandboxID, session string) {
	var wg sync.WaitGroup
	for _, w := range s.watching.list() {
		if w.part != "" || w.SandboxID != sandboxID || w.Session != session {
			continue
		}
		wg.Go(func() {
			if why, untold := errors.AsType[Reason](s.tell(w)); untold {
				w.cancel(why)
			}
		})
	}
	wg.Wait()
}

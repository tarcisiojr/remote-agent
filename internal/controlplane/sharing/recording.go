package sharing

import (
	"context"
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
// Chame antes de mostrar a tela, e só a mostre se não houver erro.
func (s *Service) Listen(w *Watch, say func(on bool) error) error {
	s.watching.mu.Lock()
	w.say = say
	s.watching.mu.Unlock()
	// Depois de registrar: quem começa a gravar agora ou acha esta conexão, ou já aparece
	// aqui.
	if s.recorded(w.SandboxID, w.Session) {
		return say(true)
	}
	return nil
}

// TellRecording avisa todos os que estão na sessão, vendo ou conduzindo, de que ela está
// sendo gravada ou deixou de ser. Quem não recebe o aviso do começo é desconectado antes de
// ela voltar.
func (s *Service) TellRecording(_ context.Context, sandboxID, session string, on bool) {
	var wg sync.WaitGroup
	for _, w := range s.watching.list() {
		if w.part != "" || w.SandboxID != sandboxID || w.Session != session {
			continue
		}
		s.watching.mu.Lock()
		say := w.say
		s.watching.mu.Unlock()
		if say == nil { // ainda não vê nada: Listen avisa
			continue
		}
		wg.Go(func() {
			if err := say(on); err != nil && on {
				w.cancel(NotTold)
			}
		})
	}
	wg.Wait()
}

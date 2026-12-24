package sharing

import (
	"errors"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
)

func TestAvisoDaGravacao(t *testing.T) {
	c := newScene(t)
	var on atomic.Bool
	c.s.UseRecordings(func(sandboxID, session string) bool { return on.Load() && sandboxID == sbx && session == "main" })
	share := c.invite("bia@x.com")
	w := c.open(c.Bia, share.ID)
	var told []bool
	say := func(on bool) error { told = append(told, on); return nil }
	// Quem ainda não vê nada não precisa ser avisado agora, nem perde a conexão.
	c.s.TellRecording(ctx, sbx, "main")
	c.alive(w)
	c.must(c.s.Listen(w, true, say))
	if len(told) != 0 {
		t.Errorf("avisou sem gravação: %v", told)
	}
	on.Store(true)
	c.s.TellRecording(ctx, sbx, "outra")
	c.s.TellRecording(ctx, "sbx-2", "main")
	if len(told) != 0 {
		t.Errorf("avisou de outra sessão: %v", told)
	}
	c.s.TellRecording(ctx, sbx, "main")
	c.s.TellRecording(ctx, sbx, "main") // repetido: nada
	on.Store(false)
	c.s.TellRecording(ctx, sbx, "main")
	on.Store(true)
	if !slices.Equal(told, []bool{true, false}) {
		t.Errorf("avisos: %v", told)
	}
	got, err := c.s.Received(ctx, c.Bia)
	if err != nil || len(got) != 1 || !got[0].Recording {
		t.Errorf("a lista não diz que a sessão é gravada: %+v %v", got, err)
	}
	// Quem chega com a gravação já em andamento sabe antes de ver.
	told = nil
	later := c.open(c.Bia, share.ID)
	c.must(c.s.Listen(later, true, say))
	if !slices.Equal(told, []bool{true}) {
		t.Errorf("quem chegou depois: %v", told)
	}
	broken := errors.New("a conexão caiu")
	silent := c.open(c.Bia, share.ID)
	if err := c.s.Listen(silent, true, func(bool) error { return broken }); !errors.Is(err, NotTold) {
		t.Errorf("sem o aviso: %v", err)
	}
	silent.Close()
	// O fim que não chega não derruba ninguém; o começo, sim, antes de TellRecording voltar.
	later.say = func(bool) error { return broken }
	on.Store(false)
	c.s.TellRecording(ctx, sbx, "main")
	c.alive(later)
	later.told = false
	on.Store(true)
	c.s.TellRecording(ctx, sbx, "main")
	if later.Err() == nil {
		t.Error("quem não recebeu o aviso continua vendo")
	}
	c.ended(later, NotTold)
	c.alive(w)
}

// Uma gravação acaba e outra começa logo, com o aviso da primeira ainda preso num navegador
// lento: a pessoa fica com o estado de agora, e não com o último que saiu.
func TestAvisoLentoNaoDesdizONovo(t *testing.T) {
	c := newScene(t)
	var on atomic.Bool
	on.Store(true)
	c.s.UseRecordings(func(string, string) bool { return on.Load() })
	w := c.open(c.Bia, c.invite("bia@x.com").ID)
	stuck, free := make(chan struct{}), make(chan struct{})
	var told []bool
	c.must(c.s.Listen(w, true, func(state bool) error {
		if w.telling.TryLock() {
			w.telling.Unlock()
			t.Error("outro aviso poderia passar na frente deste")
		}
		if !state {
			close(stuck)
			<-free
		}
		told = append(told, state)
		return nil
	}))
	on.Store(false)
	var both sync.WaitGroup
	both.Go(func() { c.s.TellRecording(ctx, sbx, "main") })
	<-stuck
	on.Store(true)
	both.Go(func() { c.s.TellRecording(ctx, sbx, "main") })
	close(free)
	both.Wait()
	if !slices.Equal(told, []bool{true, false, true}) {
		t.Errorf("avisos: %v", told)
	}
}

// A página aberta desde antes da atualização ignora o aviso: não vê a sessão gravada.
func TestPaginaAntigaNaoVeSessaoGravada(t *testing.T) {
	c := newScene(t)
	var on atomic.Bool
	c.s.UseRecordings(func(string, string) bool { return on.Load() })
	share := c.invite("bia@x.com")
	old := c.open(c.Bia, share.ID)
	say := func(bool) error { t.Error("avisou quem não entende"); return nil }
	c.must(c.s.Listen(old, false, say))
	c.alive(old)
	on.Store(true)
	c.s.TellRecording(ctx, sbx, "main")
	c.ended(old, OldPage)
	if err := c.s.Listen(c.open(c.Bia, share.ID), false, say); !errors.Is(err, OldPage) {
		t.Errorf("entrou numa sessão gravada: %v", err)
	}
}

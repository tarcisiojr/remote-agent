package sharing

import (
	"errors"
	"slices"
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
	c.s.TellRecording(ctx, sbx, "main", true)
	c.alive(w)
	c.must(c.s.Listen(w, say))
	if len(told) != 0 {
		t.Errorf("avisou sem gravação: %v", told)
	}
	on.Store(true)
	c.s.TellRecording(ctx, sbx, "outra", true)
	c.s.TellRecording(ctx, "sbx-2", "main", true)
	c.s.TellRecording(ctx, sbx, "main", true)
	c.s.TellRecording(ctx, sbx, "main", false)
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
	c.must(c.s.Listen(later, say))
	if !slices.Equal(told, []bool{true}) {
		t.Errorf("quem chegou depois: %v", told)
	}
	broken := errors.New("a conexão caiu")
	if err := c.s.Listen(later, func(bool) error { return broken }); !errors.Is(err, broken) {
		t.Errorf("sem o aviso: %v", err)
	}
	// O fim que não chega não derruba ninguém; o começo, sim, antes de TellRecording voltar.
	c.s.TellRecording(ctx, sbx, "main", false)
	c.alive(later)
	c.s.TellRecording(ctx, sbx, "main", true)
	if later.Err() == nil {
		t.Error("quem não recebeu o aviso continua vendo")
	}
	c.ended(later, NotTold)
	c.alive(w)
}

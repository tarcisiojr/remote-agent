package controlplane

import (
	"testing"
	"time"
)

// A regra inteira: sem aviso, só a de tarefa concluída que disse ter enviado
// tudo, que ninguém fixou nem tem data prometida, no prazo de quando parou.
func TestQuemSaiComAvisoESemAviso(t *testing.T) {
	const keep = int64(7 * 24 * time.Hour / time.Second)
	now := time.Now()
	stopped, promised := now.Add(-20*24*time.Hour), now.Add(5*24*time.Hour)
	for _, done := range []bool{true, false} {
		for _, work := range []WorkState{WorkClean, WorkUnsent, WorkUnknown, ""} {
			for _, pinned := range []bool{false, true} {
				for _, dated := range []bool{false, true} {
					for agreed, same := range map[int64]bool{keep: true, keep / 2: true, 2 * keep: false, 0: false} {
						sb := Sandbox{State: StateSuspended, SuspendedAt: &stopped, Work: work, Pinned: pinned, AgreedKeep: agreed}
						if dated {
							sb.DeleteAt = &promised
						}
						p := Policy{
							DoneKeep: Setting{Value: keep}, KeepSuspended: Setting{Value: keep}, PinnedPerUser: Setting{Value: 1},
						}
						d := p.deletionOf(sb, done)
						hold, silent := d.hold, d.silent
						wantHold := map[WorkState]string{WorkUnsent: HoldUnsent, WorkUnknown: HoldUnknown, "": HoldUnknown}[work]
						if done {
							wantHold = "" // sai, mas com aviso
						}
						if pinned {
							wantHold = HoldPinned
						}
						if want := done && work == WorkClean && !pinned && !dated && same; silent != want || hold != wantHold {
							t.Errorf("concluída %v, trabalho %q, fixada %v, com data %v, prazo de antes %d: segura %q, sem aviso %v", done, work, pinned, dated, agreed, hold, silent)
						}
						p.PinnedPerUser.Value = 0
						if d := p.deletionOf(sb, done); pinned && (d.silent || d.hold == HoldPinned) {
							t.Errorf("quem perde a fixação é avisado: %+v", sb)
						}
					}
				}
			}
		}
	}
}

package controlplane_test

import (
	"testing"
	"time"

	cp "remote-agents/internal/controlplane"
)

func TestPeriodoQueFalta(t *testing.T) {
	day := func(n int) time.Time { return time.Date(2026, 1, n, 0, 0, 0, 0, time.UTC) }
	var none cp.AuditGap
	for name, c := range map[string]struct {
		got          cp.AuditGap
		since, until time.Time
	}{
		"uma perda":                    {none.Lose(day(1)), day(1), day(1)},
		"perdas próximas":              {none.Lose(day(1)).Lose(day(3)), day(1), day(3)},
		"fora de ordem":                {none.Lose(day(3)).Lose(day(1)), day(1), day(3)},
		"perdas distantes":             {none.Lose(day(1)).Lose(day(20)), day(20), day(20)},
		"parada":                       {none.Open(day(5)), day(5), time.Time{}},
		"perda com a cópia parada":     {none.Open(day(5)).Lose(day(4)), day(4), time.Time{}},
		"parada logo depois da perda":  {none.Lose(day(1)).Open(day(4)), day(1), time.Time{}},
		"parada muito depois da perda": {none.Lose(day(1)).Open(day(20)), day(20), time.Time{}},
	} {
		if !c.got.Since.Equal(c.since) || !c.got.Until.Equal(c.until) {
			t.Errorf("%s: %+v", name, c.got)
		}
	}
	told := none
	if !told.Tell(day(1)) || told.Tell(day(1).Add(23*time.Hour)) || !told.Tell(day(2)) {
		t.Error("um aviso por dia")
	}
}

package recurrence_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/recurrence"
)

func TestParse(t *testing.T) {
	now := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
	for name, c := range map[string]struct {
		expr, zone string
		gap        time.Duration
		next, fail string
	}{
		"toda semana no fuso":            {"0 3 * * 0", "America/Sao_Paulo", recurrence.Daily, "2026-12-27T06:00:00Z", ""},
		"todo dia, com horário de verão": {"0 3 * * *", "America/New_York", recurrence.Daily, "2026-12-24T08:00:00Z", ""},
		"duas vezes por dia":             {"0 3,15 * * *", "UTC", recurrence.Daily, "", "pelo menos um dia"},
		"a cada 15 minutos":              {"*/15 * * * *", "UTC", 15 * time.Minute, "2026-12-23T12:15:00Z", ""},
		"a cada 5 minutos":               {"*/5 * * * *", "UTC", 15 * time.Minute, "", "pelo menos 15 minutos"},
		"atalho":                         {"@every 1s", "UTC", 0, "", "cinco campos"},
		"fuso no meio":                   {"TZ=UTC 0 3 * *", "UTC", 0, "", "cinco campos"},
		"sem fuso":                       {"0 3 * * *", "", 0, "", "fuso"},
		"fuso da máquina":                {"0 3 * * *", "Local", 0, "", "fuso"},
		"não existe":                     {"0 99 * * *", "UTC", 0, "", "não entendi"},
		"nunca acontece":                 {"0 3 31 2 *", "UTC", 0, "", "nunca"},
	} {
		s, err := recurrence.Parse(c.expr, c.zone, now, c.gap)
		if c.fail != "" {
			if !errors.Is(err, cp.ErrInvalidInput) || !strings.Contains(err.Error(), c.fail) {
				t.Errorf("%s: %v", name, err)
			}
			continue
		}
		if err != nil || s.Next(now).UTC().Format(time.RFC3339) != c.next {
			t.Errorf("%s: %v %v", name, s, err)
		}
	}
	if got := recurrence.Clean("  0  3 * *   0 "); got != "0 3 * * 0" {
		t.Errorf("espaços: %q", got)
	}
}

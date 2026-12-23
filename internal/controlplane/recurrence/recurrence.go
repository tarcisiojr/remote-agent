// Package recurrence lê a periodicidade que uma pessoa escolhe, em cinco campos do cron e
// num fuso.
package recurrence

import (
	"fmt"
	"strings"
	"time"
	_ "time/tzdata" // a imagem do control plane não tem a base de fusos

	"github.com/robfig/cron/v3"

	cp "remote-agents/internal/controlplane"
)

// Daily é o menor intervalo do que roda no máximo uma vez por dia: no dia em que o
// horário de verão começa, "todo dia às 3h" dá 23 horas.
const Daily = 23 * time.Hour

// Clean tira os espaços a mais da expressão.
func Clean(expr string) string { return strings.Join(strings.Fields(expr), " ") }

// Parse confere a expressão e que há ao menos gap entre as execuções.
func Parse(expr, zone string, now time.Time, gap time.Duration) (cron.Schedule, error) {
	// Os cinco campos são exigidos aqui: o pacote aceitaria "@every 1s" e "TZ=...".
	if len(strings.Fields(expr)) != 5 || strings.ContainsAny(expr, "@=") {
		return nil, fmt.Errorf("%w: a periodicidade precisa ter cinco campos, como 0 9 * * 1-5", cp.ErrInvalidInput)
	}
	if _, err := time.LoadLocation(zone); err != nil || zone == "" || zone == "Local" {
		return nil, fmt.Errorf("%w: fuso horário desconhecido", cp.ErrInvalidInput)
	}
	s, err := cron.ParseStandard("CRON_TZ=" + zone + " " + expr)
	if err != nil {
		return nil, fmt.Errorf("%w: não entendi a periodicidade %q", cp.ErrInvalidInput, expr)
	}
	next := s.Next(now)
	if next.IsZero() {
		return nil, fmt.Errorf("%w: essa periodicidade nunca acontece", cp.ErrInvalidInput)
	}
	for range 200 {
		after := s.Next(next)
		if after.IsZero() {
			break
		}
		if after.Sub(next) < gap {
			return nil, fmt.Errorf("%w: deixe pelo menos %s entre as execuções", cp.ErrInvalidInput, inWords(gap))
		}
		next = after
	}
	return s, nil
}

func inWords(gap time.Duration) string {
	if gap == Daily {
		return "um dia"
	}
	return fmt.Sprintf("%d minutos", int(gap.Minutes()))
}

package controlplane_test

import (
	"context"
	"errors"
	"math"
	"testing"
	"time"

	"remote-agents/internal/agenttoken"
	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/cptest"
	"remote-agents/internal/controlplane/storetest"
)

// edgeStore guarda a consulta: aqui se conferem as bordas dos dias, que o serviço
// calcula.
type edgeStore struct {
	*storetest.Faulty
	got cp.UsageQuery
}

func (s *edgeStore) Usage(ctx context.Context, q cp.UsageQuery) (cp.UsageReport, error) {
	s.got = q
	return s.Faulty.Usage(ctx, q)
}

func setupUsage(t *testing.T, now time.Time) (cptest.Env, *edgeStore) {
	t.Helper()
	e := cptest.Setup(t, nil, nil)
	db := &edgeStore{Faulty: storetest.NewFaulty(e.Store)}
	e.Build(cp.Config{AgentKeys: agenttoken.Keys{Current: cptest.Key}}, db, e.Prov, nil, nil)
	e.Svc.UseClock(func() time.Time { return now })
	return e, db
}

func TestOsDiasComecamNoFusoPedido(t *testing.T) {
	now := time.Date(2026, 3, 10, 2, 30, 0, 0, time.UTC)
	for name, tt := range map[string]struct {
		req   cp.UsageRequest
		first string  // quando o primeiro dia começa
		hours []int64 // quanto dura cada dia
	}{
		"UTC":              {cp.UsageRequest{From: "2026-03-09", To: "2026-03-10"}, "2026-03-09T00:00:00Z", []int64{24, 24}},
		"São Paulo":        {cp.UsageRequest{From: "2026-03-09", To: "2026-03-09", TimeZone: "America/Sao_Paulo"}, "2026-03-09T03:00:00Z", []int64{24}},
		"meia hora":        {cp.UsageRequest{From: "2026-03-09", To: "2026-03-09", TimeZone: "Asia/Kolkata"}, "2026-03-08T18:30:00Z", []int64{24}},
		"dia de 23 h":      {cp.UsageRequest{From: "2026-03-07", To: "2026-03-09", TimeZone: "America/New_York"}, "2026-03-07T05:00:00Z", []int64{24, 23, 24}},
		"dia de 25 h":      {cp.UsageRequest{From: "2025-11-01", To: "2025-11-03", TimeZone: "America/New_York"}, "2025-11-01T04:00:00Z", []int64{24, 25, 24}},
		"meia-noite salta": {cp.UsageRequest{From: "2025-09-06", To: "2025-09-08", TimeZone: "America/Santiago"}, "2025-09-06T04:00:00Z", []int64{24, 23, 24}},
	} {
		t.Run(name, func(t *testing.T) {
			e, db := setupUsage(t, now)
			view, err := e.Svc.Usage(context.Background(), e.Ana, tt.req)
			if err != nil {
				t.Fatal(err)
			}
			edges := db.got.Edges
			if got := edges[0].UTC().Format(time.RFC3339); got != tt.first {
				t.Errorf("começa em %s, esperado %s", got, tt.first)
			}
			if len(view.Days) != len(tt.hours) || view.Days[0].Date != tt.req.From || view.Days[len(view.Days)-1].Date != tt.req.To {
				t.Fatalf("dias: %+v", view.Days)
			}
			for i, want := range tt.hours {
				if got := int64(edges[i+1].Sub(edges[i]).Hours()); got != want {
					t.Errorf("%s dura %d h, esperado %d", view.Days[i].Date, got, want)
				}
			}
		})
	}
}

// O mesmo trecho tem o mesmo total em qualquer fuso, e os dias fecham com ele.
func TestOTotalNaoDependeDoFuso(t *testing.T) {
	ctx := context.Background()
	e, _ := setupUsage(t, time.Now())
	sb := cptest.RunningSandbox(t, e)
	e.Store.ElapseUsage(50 * time.Hour)
	if err := e.Store.DeleteSandbox(ctx, sb.ID); err != nil {
		t.Fatal(err)
	}
	for _, zone := range []string{"UTC", "America/Sao_Paulo", "Asia/Kolkata", "America/New_York"} {
		view, err := e.Svc.Usage(ctx, e.Ana, cp.UsageRequest{TimeZone: zone})
		if err != nil {
			t.Fatal(err)
		}
		var days int64
		for _, d := range view.Days {
			days += d.RunSeconds
		}
		if len(view.Days) != 30 || math.Abs(float64(view.Totals.RunSeconds-50*3600)) > 5 || math.Abs(float64(days-view.Totals.RunSeconds)) > 5 {
			t.Errorf("%s: %d dias, total %d s, soma dos dias %d s", zone, len(view.Days), view.Totals.RunSeconds, days)
		}
	}
}

func TestPeriodoPadraoEhOsUltimosTrintaDias(t *testing.T) {
	// 2h30 em UTC ainda é ontem em São Paulo.
	e, _ := setupUsage(t, time.Date(2026, 3, 10, 2, 30, 0, 0, time.UTC))
	view, err := e.Svc.Usage(context.Background(), e.Ana, cp.UsageRequest{TimeZone: "America/Sao_Paulo"})
	if err != nil || view.From != "2026-02-08" || view.To != "2026-03-09" || view.Scope != cp.UsageMine {
		t.Errorf("padrão: %+v %v", view, err)
	}
	view, err = e.Svc.Usage(context.Background(), e.Ana, cp.UsageRequest{From: "2026-01-01", To: "2026-04-02"})
	if err != nil || len(view.Days) != cp.UsageMaxDays {
		t.Errorf("92 dias cabem: %d %v", len(view.Days), err)
	}
}

func TestRecusasDaConsultaDeUso(t *testing.T) {
	e, _ := setupUsage(t, time.Date(2026, 3, 10, 12, 0, 0, 0, time.UTC))
	for name, tt := range map[string]struct {
		req   cp.UsageRequest
		param string
	}{
		"alcance":            {cp.UsageRequest{Scope: "todos"}, "scope"},
		"sem o time":         {cp.UsageRequest{Scope: cp.UsageTeam}, "teamId"},
		"time sem alcance":   {cp.UsageRequest{TeamID: "t1"}, "teamId"},
		"fuso":               {cp.UsageRequest{TimeZone: "Marte/Olimpo"}, "timeZone"},
		"fuso do servidor":   {cp.UsageRequest{TimeZone: "Local"}, "timeZone"},
		"começo":             {cp.UsageRequest{From: "2026-02-30"}, "from"},
		"fim":                {cp.UsageRequest{To: "10/03/2026"}, "to"},
		"invertido":          {cp.UsageRequest{From: "2026-03-02", To: "2026-03-01"}, "from"},
		"93 dias":            {cp.UsageRequest{From: "2026-01-01", To: "2026-04-03"}, "from"},
		"começo no futuro":   {cp.UsageRequest{From: "2026-03-11"}, "from"},
		"período de séculos": {cp.UsageRequest{From: "0001-01-01", To: "9999-12-31"}, "from"},
	} {
		_, err := e.Svc.Usage(context.Background(), e.Ana, tt.req)
		bad, ok := errors.AsType[*cp.UsageParamError](err)
		if !ok || bad.Param != tt.param || !errors.Is(err, cp.ErrInvalidInput) || bad.Error() == "" {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestUsoComOBancoForaDoAr(t *testing.T) {
	e, db := setupUsage(t, time.Now())
	db.Fail("Usage")
	if _, err := e.Svc.ExportUsage(context.Background(), e.Admin, cp.UsageRequest{Scope: cp.UsageOrganization}); err == nil {
		t.Error("a falha deveria aparecer")
	}
	if page, _ := e.Store.PageAudit(context.Background(), cp.PageQuery{Limit: 1}); len(page) > 0 && page[0].Action == "usage.export" {
		t.Error("o que não saiu não vai para a auditoria")
	}
}

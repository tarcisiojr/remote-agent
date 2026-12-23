package controlplane_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/cptest"
	"remote-agents/internal/controlplane/storetest"
)

// auditLog são os registros da ação, do mais novo para o mais antigo.
func auditLog(t *testing.T, e cptest.AutoEnv, action string) []cp.AuditEntry {
	t.Helper()
	list, err := e.Store.PageAudit(context.Background(), cp.PageQuery{Limit: 1000, Filters: []cp.Filter{{Field: "action", Values: []any{action}}}})
	if err != nil {
		t.Fatal(err)
	}
	return list
}

func TestPrazosDosRegistros(t *testing.T) {
	ctx := context.Background()
	e, db := cptest.SetupFaulty(t, nil)
	view, err := e.Svc.Retention(ctx, e.Admin)
	if err != nil || view.Retention != (cp.DataRetention{UsageDays: 400}) || view.Retention != view.Defaults || view.AuditMinDays != cp.DefaultAuditMinDays {
		t.Fatalf("de fábrica nada muda: %+v %v", view, err)
	}
	for name, r := range map[string]cp.DataRetention{
		"auditoria abaixo do mínimo": {AuditDays: cp.DefaultAuditMinDays - 1}, "negativo": {AuditDays: -1}, "tarefas": {TaskDays: 1},
		"execução": {UsageDays: 5}, "demais": {TaskDays: cp.MaxRetentionDays + 1},
	} {
		_, preview := e.Svc.PreviewRetention(ctx, e.Admin, r)
		if err := e.Svc.SetRetention(ctx, e.Admin, r, true); !errors.Is(err, cp.ErrInvalidInput) || !errors.Is(preview, cp.ErrInvalidInput) {
			t.Errorf("%s: %v, na prévia %v", name, err, preview)
		}
	}
	shorter := cp.DataRetention{AuditDays: 200, UsageDays: 400}
	if effect, err := e.Svc.PreviewRetention(ctx, e.Admin, shorter); err != nil || !effect.Shortens {
		t.Errorf("prévia: %+v %v", effect, err)
	}
	if err := e.Svc.SetRetention(ctx, e.Admin, shorter, false); !errors.Is(err, cp.ErrInvalidInput) || len(auditLog(t, e, "retention.update")) != 0 {
		t.Errorf("um prazo menor sem confirmar: %v", err)
	}
	if err := e.Svc.SetRetention(ctx, e.Admin, shorter, true); err != nil {
		t.Fatal(err)
	}
	if log := auditLog(t, e, "retention.update"); len(log) != 1 || log[0].Detail != "auditoria=sempre tarefas=sempre execução=400d → auditoria=200d tarefas=sempre execução=400d" {
		t.Errorf("auditoria da mudança: %+v", log)
	}
	// Quem leu antes da mudança não a desfaz sem ver, nem com a confirmação.
	if err := e.Svc.SetRetention(ctx, e.Admin, cp.DataRetention{UsageDays: 100}, true); !errors.Is(err, cp.ErrConflict) {
		t.Errorf("revisão antiga: %v", err)
	}
	longer := cp.DataRetention{AuditDays: 300, UsageDays: 0, Revision: 1}
	if err := e.Svc.SetRetention(ctx, e.Admin, longer, false); err != nil {
		t.Errorf("guardar por mais tempo não pede confirmação: %v", err)
	}
	for name, err := range map[string]error{
		"ler":    func() error { _, err := e.Svc.Retention(ctx, e.Ana); return err }(),
		"prévia": func() error { _, err := e.Svc.PreviewRetention(ctx, e.Ana, longer); return err }(),
		"mudar":  e.Svc.SetRetention(ctx, e.Ana, longer, true),
	} {
		if !errors.Is(err, cp.ErrForbidden) {
			t.Errorf("%s, sem administrar: %v", name, err)
		}
	}
	db.Fail("DataRetention")
	_, preview := e.Svc.PreviewRetention(ctx, e.Admin, longer)
	for name, err := range map[string]error{"prévia": preview, "mudar": e.Svc.SetRetention(ctx, e.Admin, longer, true), "limpar": e.Svc.PurgeExpired(ctx)} {
		if !errors.Is(err, storetest.ErrInjected) {
			t.Errorf("%s sem saber os prazos: %v", name, err)
		}
	}
	db.Fail("SetDataRetention")
	longer.Revision = 2
	if err := e.Svc.SetRetention(ctx, e.Admin, longer, true); !errors.Is(err, storetest.ErrInjected) {
		t.Errorf("banco fora: %v", err)
	}
}

func TestLimpezaDosRegistros(t *testing.T) {
	ctx := context.Background()
	e, db := cptest.SetupFaulty(t, nil)
	for range 3 {
		if err := db.AppendAudit(ctx, cp.AuditEntry{Actor: "Ana", Action: "antiga"}); err != nil {
			t.Fatal(err)
		}
	}
	later := time.Now().AddDate(0, 0, 201)
	e.Svc.UseClock(func() time.Time { return later })
	if err := e.Svc.PurgeExpired(ctx); err != nil || len(auditLog(t, e, "antiga")) != 3 {
		t.Fatalf("de fábrica a auditoria fica: %v", err)
	}
	r := cp.DataRetention{AuditDays: 200, UsageDays: 400}
	if effect, err := e.Svc.PreviewRetention(ctx, e.Admin, r); err != nil || effect.Audit != 3 {
		t.Errorf("a prévia: %+v %v", effect, err)
	}
	if err := e.Svc.SetRetention(ctx, e.Admin, r, true); err != nil {
		t.Fatal(err)
	}
	// A falha de um tipo não segura os outros.
	db.Fail("PurgeExpired:usage")
	if err := e.Svc.PurgeExpired(ctx); !errors.Is(err, storetest.ErrInjected) || len(auditLog(t, e, "antiga")) != 0 {
		t.Errorf("a auditoria venceu e ficou: %v", err)
	}
	db.Fail()
	log := auditLog(t, e, "retention.purge")
	if len(log) != 1 || log[0].Actor != cp.Platform.Name || !strings.HasPrefix(log[0].Detail, "auditoria: ") || strings.Contains(log[0].Detail, "antiga") {
		t.Errorf("a limpeza na auditoria: %+v", log)
	}
}

// O mínimo da instalação pode subir depois de os prazos serem salvos: vale o maior.
func TestMinimoDaAuditoriaNaoSeFura(t *testing.T) {
	ctx := context.Background()
	e, db := cptest.SetupFaulty(t, nil)
	if err := db.SetDataRetention(ctx, cp.DataRetention{AuditDays: 30}, cp.AuditEntry{Action: "antiga"}); err != nil {
		t.Fatal(err)
	}
	later := time.Now().AddDate(0, 0, 100)
	e.Svc.UseClock(func() time.Time { return later })
	view, err := e.Svc.Retention(ctx, e.Admin)
	if err != nil || view.Retention.AuditDays != cp.DefaultAuditMinDays {
		t.Errorf("o prazo que vale: %+v %v", view, err)
	}
	if err := e.Svc.PurgeExpired(ctx); err != nil || len(auditLog(t, e, "antiga")) != 1 {
		t.Errorf("apagou antes do mínimo: %v", err)
	}
}

func TestAvisoAAdministracao(t *testing.T) {
	ctx := context.Background()
	e, db := cptest.SetupFaulty(t, nil)
	c := &chat{}
	e.Svc.UseNotifier(c, "https://agentes.example.com")
	other, err := e.Store.UpsertUser(ctx, cp.User{Subject: "d", Email: "d@x.com", Name: "Duda", Role: cp.RoleAdmin})
	if err == nil {
		err = e.Store.SetUserAccess(ctx, other.ID, cp.RoleAdmin, true)
	}
	if err != nil {
		t.Fatal(err)
	}
	e.Svc.NotifyAdmins(ctx, "parou")
	e.Svc.Wait()
	if got := c.all(); len(got) != 1 || got[0] != e.Admin.ID+"|parou" {
		t.Errorf("só quem administra e tem acesso: %v", got)
	}
	db.Fail("ListUsers")
	e.Svc.NotifyAdmins(ctx, "parou")
	e.Svc.Wait()
	if len(c.all()) != 1 {
		t.Error("avisou sem saber a quem")
	}
}

func TestRotinaDaLimpeza(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	e, _ := cptest.SetupFaulty(t, nil)
	if err := e.Store.AppendAudit(ctx, cp.AuditEntry{Action: "antiga"}); err != nil {
		t.Fatal(err)
	}
	if err := e.Svc.SetRetention(ctx, e.Admin, cp.DataRetention{AuditDays: 200}, true); err != nil {
		t.Fatal(err)
	}
	e.Svc.UseClock(func() time.Time { return time.Now().AddDate(1, 0, 0) })
	done := make(chan struct{})
	go func() { defer close(done); e.Svc.WatchRetention(ctx, time.Millisecond) }()
	for deadline := time.Now().Add(5 * time.Second); len(auditLog(t, e, "retention.purge")) == 0; time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("a rotina não rodou")
		}
	}
	cancel()
	<-done
	if left := auditLog(t, e, "antiga"); len(left) != 0 {
		t.Errorf("ficaram: %+v", left)
	}
}

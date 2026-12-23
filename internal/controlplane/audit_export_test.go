package controlplane_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/cptest"
	"remote-agents/internal/controlplane/storetest"
)

// exported lê o arquivo inteiro, como quem o baixa.
func exported(e cptest.AutoEnv, user cp.User, filters ...cp.Filter) ([]cp.ExportedAudit, error) {
	var out []cp.ExportedAudit
	err := e.Svc.ExportAudit(context.Background(), user, cp.AuditJSONL, filters, func(page []cp.ExportedAudit) error {
		out = append(out, page...)
		return nil
	})
	return out, err
}

func TestExportarAAuditoria(t *testing.T) {
	ctx := context.Background()
	e, db := cptest.SetupFaulty(t, nil)
	const total = 2500 // mais de duas páginas
	start := time.Now().Add(-time.Hour)
	for i := range total {
		at := start.Add(time.Duration(i) * time.Microsecond)
		if err := db.AppendAudit(ctx, cp.AuditEntry{At: at, ActorID: e.Ana.ID, Actor: "Ana", Action: "team.create", Target: fmt.Sprint(i)}); err != nil {
			t.Fatal(err)
		}
	}
	list, err := exported(e, e.Admin, cp.Filter{Field: "action", Values: []any{"team.create"}})
	if err != nil || len(list) != total {
		t.Fatalf("saíram %d: %v", len(list), err)
	}
	seen := map[string]bool{}
	for i, x := range list {
		var line struct {
			ID   string
			Data cp.AuditEventData
		}
		if x.Entry.Target != fmt.Sprint(i) || json.Unmarshal(x.Raw, &line) != nil || line.ID != x.ID || line.Data.Entry.Target != x.Entry.Target || seen[x.ID] {
			t.Fatalf("linha %d: %+v %s", i, x, x.Raw)
		}
		seen[x.ID] = true
	}
	// A própria exportação fica na auditoria, com quem fez e o que pediu.
	own, err := exported(e, e.Admin, cp.Filter{Field: "action", Values: []any{"audit.export"}})
	if err != nil || len(own) != 1 || own[0].Entry.Actor.ID != e.Admin.ID || own[0].Entry.Detail != `formato=jsonl action="team.create"` {
		t.Errorf("registro da exportação: %+v %v", own, err)
	}
	// Sem o registro, nada sai.
	db.Fail("AppendAudit")
	if list, err := exported(e, e.Admin); !errors.Is(err, storetest.ErrInjected) || len(list) != 0 {
		t.Errorf("sem registrar, saíram %d: %v", len(list), err)
	}
	db.Fail("PageAudit")
	if _, err := exported(e, e.Admin); !errors.Is(err, storetest.ErrInjected) {
		t.Errorf("banco fora: %v", err)
	}
	db.Fail()
	// O banco cai no meio: quem baixa sabe que faltou.
	pages := 0
	err = e.Svc.ExportAudit(ctx, e.Admin, cp.AuditCSV, nil, func([]cp.ExportedAudit) error {
		pages++
		db.Fail("PageAudit")
		return nil
	})
	if !errors.Is(err, storetest.ErrInjected) || pages != 1 {
		t.Errorf("falha no meio: %d trechos, %v", pages, err)
	}
	db.Fail()
	gone := errors.New("quem baixava saiu")
	if err := e.Svc.ExportAudit(ctx, e.Admin, cp.AuditCSV, nil, func([]cp.ExportedAudit) error { return gone }); !errors.Is(err, gone) {
		t.Errorf("destino fechado: %v", err)
	}
	if err := e.Svc.ExportAudit(ctx, e.Admin, "xml", nil, nil); !errors.Is(err, cp.ErrInvalidInput) {
		t.Errorf("formato: %v", err)
	}
	if _, err := exported(e, e.Ana); !errors.Is(err, cp.ErrForbidden) {
		t.Errorf("quem não administra nem audita: %v", err)
	}
}

// A auditoria que entra durante a exportação não a faz durar para sempre.
func TestExportacaoTermina(t *testing.T) {
	ctx := context.Background()
	e, db := cptest.SetupFaulty(t, nil)
	add := func(n int) {
		for range n {
			if err := db.AppendAudit(ctx, cp.AuditEntry{Actor: "Ana", Action: "team.create"}); err != nil {
				t.Fatal(err)
			}
		}
	}
	add(1000)
	time.Sleep(2 * time.Millisecond)
	pages := 0
	err := e.Svc.ExportAudit(ctx, e.Admin, cp.AuditJSONL, nil, func([]cp.ExportedAudit) error {
		if pages++; pages > 5 {
			return errors.New("não termina")
		}
		time.Sleep(2 * time.Millisecond)
		add(1000)
		return nil
	})
	if err != nil {
		t.Error(err)
	}
}

// O que alguém escreveu, e o nome da sessão, não saem da plataforma.
func TestAuditoriaParaForaSemConteudo(t *testing.T) {
	for _, c := range []struct {
		action, detail, want string
		hidden               bool
	}{
		{"team.create", "Vendas", "Vendas", false},
		{"team.create", "", "", false},
		{"task.instruction", "apague o banco", "", true},
		{"acao.que.ninguem.classificou", "segredo", "", true},
		{"session.create", "corrigir-login", "", true},
		{"session.kill", "corrigir-login", "", true},
		{"session.control_give", "sessão=corrigir-login com=bia@example.com até=x", "sessão=oculta com=bia@example.com até=x", false},
		{"session.access_on", "sessão=corrigir-login com=bia@example.com acesso=anexos", "sessão=oculta com=bia@example.com acesso=anexos", false},
		{"session.preview_open", "sessão=corrigir-login dono=ana@example.com porta=3000", "sessão=oculta dono=ana@example.com porta=3000", false},
		{"session.attachment_download", `sessão=corrigir-login dono=ana@example.com arquivo="senhas.txt"`, "", true},
	} {
		got := cp.AuditEntry{Action: c.action, Detail: c.detail}.Outside()
		if got.Detail != c.want || got.DetailHidden != c.hidden {
			t.Errorf("%s: %+v", c.action, got)
		}
	}
	got := cp.AuditEntry{Action: "team.create", Detail: "a sessão=corrigir-login b"}.Outside()
	if strings.Contains(got.Detail, "corrigir") || got.Detail != "a sessão=oculta b" {
		t.Errorf("sessão no meio do detalhe: %q", got.Detail)
	}
	if p := (cp.AuditEntry{ActorID: cp.Platform.ID, Actor: cp.Platform.Name}).Outside(); p.Actor.ID != "" || p.Actor.Name == "" {
		t.Errorf("a plataforma não é uma pessoa: %+v", p.Actor)
	}
}

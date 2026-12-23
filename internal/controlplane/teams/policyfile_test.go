package teams_test

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/cptest"
	"remote-agents/internal/controlplane/policyfile"
	"remote-agents/internal/controlplane/storetest"
	"remote-agents/internal/controlplane/teams"
)

func TestAplicarPerfil(t *testing.T) {
	e := cptest.Setup(t, nil, nil)
	s := teams.New(e.Store, e.Svc, cptest.NoAccounts{})
	told := 0
	s.AccessChanged = func(context.Context) { told++ }
	restricted := teams.PolicySource{Profile: policyfile.Restricted}

	seen, err := s.ComparePolicy(ctx, e.Admin, restricted)
	if err != nil || len(seen.Changes) == 0 || told != 0 {
		t.Fatalf("comparar: %+v %v", seen, err)
	}
	if o, _ := e.Store.Organization(ctx); !reflect.DeepEqual(o.Policy, cp.TeamPolicy{}) {
		t.Fatalf("comparar gravou %+v", o.Policy)
	}
	if _, err := s.ApplyPolicy(ctx, e.Admin, restricted, ""); !errors.Is(err, cp.ErrInvalidInput) {
		t.Errorf("sem comparar: %v", err)
	}

	// Outra pessoa muda uma regra de tokens depois da comparação.
	if err := e.Store.SetAPITokenPolicy(ctx, cp.APITokenPolicy{Enabled: true, MaxDays: 30}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ApplyPolicy(ctx, e.Admin, restricted, seen.Revision); !errors.Is(err, cp.ErrPolicyChanged) {
		t.Errorf("as regras mudaram desde a comparação: %v", err)
	}
	if strings.Contains(audited(t, e), "policy_apply") || told != 0 {
		t.Error("a recusa deixou rastro de aplicada")
	}

	seen, _ = s.ComparePolicy(ctx, e.Admin, restricted)
	if done, err := s.ApplyPolicy(ctx, e.Admin, restricted, seen.Revision); err != nil || !reflect.DeepEqual(done, seen) || told != 1 {
		t.Fatalf("aplicar: %+v %v, avisou %d", done, err, told)
	}
	now, _ := e.Store.SecurityRules(ctx)
	if p := cp.EffectiveRules(now.TeamPolicy, nil); p.Sandbox.Docker.Value || p.Webhooks.Value || p.Sharing.Watch.Value || now.APITokens != (cp.APITokenPolicy{MaxDays: 30}) || now.Profiles.PersonalSkills {
		t.Errorf("ficou %+v", now)
	}
	log := audited(t, e)
	for _, want := range []string{"organization.policy_apply (perfil restricted: ", "sandbox.docker de true para false", "apiTokens.enabled de true para false"} {
		if !strings.Contains(log, want) {
			t.Errorf("faltou %q em %s", want, log)
		}
	}
	// Quem administra lê também o que outra pessoa aplicou.
	reader := e.Admin
	reader.ID = "outra-administradora"
	page, err := e.Svc.PageAudit(ctx, reader, cp.PageQuery{Limit: 200})
	if i := slices.IndexFunc(page, func(a cp.AuditEntry) bool { return a.Action == "organization.policy_apply" }); err != nil || i < 0 || page[i].DetailHidden {
		t.Errorf("detalhe da auditoria: %v %v", page, err)
	}

	// Aplicar o que já vale não grava, não avisa e não enche a auditoria.
	seen, _ = s.ComparePolicy(ctx, e.Admin, restricted)
	if done, err := s.ApplyPolicy(ctx, e.Admin, restricted, seen.Revision); err != nil || len(done.Changes) != 0 || told != 1 || audited(t, e) != log {
		t.Errorf("de novo: %+v %v", done, err)
	}

	// Voltar ao Padrão afrouxa, e a auditoria o diz.
	standard := teams.PolicySource{Profile: policyfile.Standard}
	seen, _ = s.ComparePolicy(ctx, e.Admin, standard)
	if _, err := s.ApplyPolicy(ctx, e.Admin, standard, seen.Revision); err != nil {
		t.Fatal(err)
	}
	if log := audited(t, e); !strings.Contains(log, "sandbox.docker de false para true (afrouxou)") {
		t.Error(log)
	}
}

func TestExportarEAplicarArquivo(t *testing.T) {
	e := cptest.Setup(t, nil, nil)
	s := teams.New(e.Store, e.Svc, cptest.NoAccounts{})
	doc, err := s.ExportPolicy(ctx, e.Admin, "")
	if err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(doc)
	file := teams.PolicySource{File: string(data)}
	if c, err := s.ComparePolicy(ctx, e.Admin, file); err != nil || len(c.Changes) != 0 || len(c.Kept) != 0 {
		t.Errorf("o que se exportou é o que vale: %+v %v", c, err)
	}
	ready, err := s.ExportPolicy(ctx, e.Admin, policyfile.Restricted)
	if err != nil || !reflect.DeepEqual(ready, policyfile.Profiles()[policyfile.Restricted].Document()) {
		t.Errorf("perfil: %+v %v", ready, err)
	}

	for name, from := range map[string]teams.PolicySource{
		"nada":         {},
		"os dois":      {Profile: policyfile.Standard, File: string(data)},
		"outro perfil": {Profile: "aberto"},
		"torto":        {File: "{"},
	} {
		if _, err := s.ComparePolicy(ctx, e.Admin, from); !errors.Is(err, cp.ErrInvalidInput) {
			t.Errorf("comparar %s: %v", name, err)
		}
		if _, err := s.ApplyPolicy(ctx, e.Admin, from, "x"); !errors.Is(err, cp.ErrInvalidInput) {
			t.Errorf("aplicar %s: %v", name, err)
		}
	}
	if _, err := s.ExportPolicy(ctx, e.Admin, "aberto"); !errors.Is(err, cp.ErrInvalidInput) {
		t.Errorf("exportar outro perfil: %v", err)
	}

	// Só quem administra, e nunca com um token de API.
	byToken := e.Admin
	byToken.Token = &cp.TokenUse{Scopes: cp.Scopes}
	for name, who := range map[string]cp.User{"dev": e.Ana, "token de quem administra": byToken} {
		_, exported := s.ExportPolicy(ctx, who, "")
		_, compared := s.ComparePolicy(ctx, who, file)
		_, applied := s.ApplyPolicy(ctx, who, file, "x")
		for _, err := range []error{exported, compared, applied} {
			if !errors.Is(err, cp.ErrForbidden) {
				t.Errorf("%s: %v", name, err)
			}
		}
	}
}

func TestArquivoComOBancoFora(t *testing.T) {
	e := cptest.Setup(t, nil, nil)
	from := teams.PolicySource{Profile: policyfile.Restricted}
	seen, err := teams.New(e.Store, e.Svc, cptest.NoAccounts{}).ComparePolicy(ctx, e.Admin, from)
	if err != nil {
		t.Fatal(err)
	}
	db := storetest.NewFaulty(e.Store)
	s := teams.New(db, e.Svc, cptest.NoAccounts{})
	for _, op := range []string{"SecurityRules", "SetSecurityRules"} {
		db.Fail(op)
		if _, err := s.ApplyPolicy(ctx, e.Admin, from, seen.Revision); !errors.Is(err, storetest.ErrInjected) {
			t.Errorf("%s: %v", op, err)
		}
		if _, err := s.ExportPolicy(ctx, e.Admin, ""); (op == "SecurityRules") != errors.Is(err, storetest.ErrInjected) {
			t.Errorf("exportar com %s fora: %v", op, err)
		}
	}
	if o, _ := e.Store.Organization(ctx); !reflect.DeepEqual(o.Policy, cp.TeamPolicy{}) || strings.Contains(audited(t, e), "policy_apply") {
		t.Errorf("a falha mudou %+v", o.Policy)
	}
}

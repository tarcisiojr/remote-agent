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
	s.WouldBlock = func(context.Context, cp.TeamPolicy) (int, error) { return 0, storetest.ErrInjected }
	if _, err := s.ComparePolicy(ctx, e.Admin, from); !errors.Is(err, storetest.ErrInjected) {
		t.Errorf("sem contar os blueprints: %v", err)
	}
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

// A revisão é a das regras e a da origem: o que se aplica é o que se comparou.
func TestAplicaSoOQueSeComparou(t *testing.T) {
	e := cptest.Setup(t, nil, nil)
	s := teams.New(e.Store, e.Svc, cptest.NoAccounts{})
	var asked cp.TeamPolicy
	s.WouldBlock = func(_ context.Context, org cp.TeamPolicy) (int, error) { asked = org; return 2, nil }
	seen, err := s.ComparePolicy(ctx, e.Admin, teams.PolicySource{Profile: policyfile.Restricted})
	if err != nil || seen.BlockedBlueprints != 2 || asked.Blueprints.Unverified == nil || !*asked.Blueprints.Unverified {
		t.Fatalf("%+v %v, com %+v", seen, err, asked.Blueprints)
	}
	other := teams.PolicySource{File: `{"format": "remote-agents/policy", "version": 1, "scope": "organization", "rules": {"boardMovers": true}}`}
	if _, err := s.ApplyPolicy(ctx, e.Admin, other, seen.Revision); !errors.Is(err, cp.ErrPolicyChanged) {
		t.Errorf("outro arquivo com a revisão desta comparação: %v", err)
	}
	if c, err := s.ComparePolicy(ctx, e.Admin, other); err != nil || c.BlockedBlueprints != 0 {
		t.Errorf("o arquivo não muda as imagens: %+v %v", c, err)
	}
}

// auditSeen anota se cada registro foi pedido com um contexto que ainda vale.
type auditSeen struct {
	teams.Sandboxes
	alive []bool
}

func (a *auditSeen) Audit(ctx context.Context, user cp.User, action, target, detail string) {
	a.alive = append(a.alive, ctx.Err() == nil)
	a.Sandboxes.Audit(ctx, user, action, target, detail)
}

// Quem fecha a aba logo depois de mudar uma regra não apaga o rastro, nem impede que o
// que dependia dela acabe.
func TestFecharAAbaNaoPerdeAAuditoria(t *testing.T) {
	e := cptest.Setup(t, nil, nil)
	audit := &auditSeen{Sandboxes: e.Svc}
	s := teams.New(e.Store, audit, cptest.NoAccounts{})
	web, err := s.Create(ctx, e.Admin, "Web")
	if err != nil {
		t.Fatal(err)
	}
	restricted := teams.PolicySource{Profile: policyfile.Restricted}
	seen, err := s.ComparePolicy(ctx, e.Admin, restricted)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		action string
		change func(context.Context) error
	}{
		{"organization.policy_apply", func(ctx context.Context) error {
			_, err := s.ApplyPolicy(ctx, e.Admin, restricted, seen.Revision)
			return err
		}},
		{"organization.update", func(ctx context.Context) error {
			_, err := s.SetOrganization(ctx, e.Admin, "Acme", teams.PolicyChange{}, "")
			return err
		}},
		{"team.update", func(ctx context.Context) error {
			_, err := s.Update(ctx, e.Admin, web.ID, "Web", teams.PolicyChange{}, "")
			return err
		}},
	} {
		closed, leave := context.WithCancel(ctx)
		leave()
		told := false
		s.AccessChanged = func(ctx context.Context) {
			told = true
			if ctx.Err() != nil || !strings.Contains(audited(t, e), c.action) {
				t.Errorf("%s: ao encerrar os acessos, contexto %v e auditoria %s", c.action, ctx.Err(), audited(t, e))
			}
		}
		if err := c.change(closed); err != nil || !told {
			t.Errorf("%s: %v, avisou=%t", c.action, err, told)
		}
	}
	if slices.Contains(audit.alive, false) {
		t.Errorf("auditoria pedida com o contexto da aba fechada: %v", audit.alive)
	}
}

// O branch com caractere invisível, gravado antes de ele ser recusado, não prende as regras.
func TestBranchInvisivelJaGravadoNaoPrendeAsRegras(t *testing.T) {
	e := cptest.Setup(t, nil, nil)
	s := teams.New(e.Store, e.Svc, cptest.NoAccounts{})
	old := cp.Organization{Name: "Acme", Policy: cp.TeamPolicy{Git: cp.GitRules{Protected: []string{"main\u200b"}}}}
	if err := e.Store.SetOrganization(ctx, old); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ExportPolicy(ctx, e.Admin, ""); err != nil {
		t.Errorf("exportar: %v", err)
	}
	from := teams.PolicySource{Profile: policyfile.Restricted}
	seen, err := s.ComparePolicy(ctx, e.Admin, from)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.ApplyPolicy(ctx, e.Admin, from, seen.Revision); err != nil {
		t.Errorf("aplicar: %v", err)
	}
	if _, err := s.SetOrganization(ctx, e.Admin, "Acme 2", teams.PolicyChange{}, ""); err != nil {
		t.Errorf("mudar o resto: %v", err)
	}
	if _, err := s.SetOrganization(ctx, e.Admin, "Acme 2", teams.PolicyChange{Git: &cp.GitRules{Protected: []string{"main"}}}, ""); err != nil {
		t.Errorf("corrigir o nome: %v", err)
	}
}

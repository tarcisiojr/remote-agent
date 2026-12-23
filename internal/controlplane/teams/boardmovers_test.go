package teams_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/cptest"
	"remote-agents/internal/controlplane/teams"
)

// A organização permite que quem move cartões comande o agente; o time só recusa.
func TestQuemMoveCartoesComandaSoSeAOrganizacaoDeixar(t *testing.T) {
	ctx := context.Background()
	e := cptest.Setup(t, nil, nil)
	s := teams.New(e.Store, e.Svc, cptest.NoAccounts{})
	web, err := s.Create(ctx, e.Admin, "Web")
	if err != nil {
		t.Fatal(err)
	}
	allowed := func(teamID string) bool {
		t.Helper()
		ok, err := e.Svc.BoardMovers(ctx, teamID)
		if err != nil {
			t.Fatal(err)
		}
		return ok
	}
	if allowed("") || allowed(web.ID) {
		t.Fatal("o padrão é recusar")
	}
	if _, err := s.SetOrganization(ctx, e.Admin, "Acme", teams.PolicyChange{BoardMovers: new(true)}, ""); err != nil {
		t.Fatal(err)
	}
	if !allowed("") || !allowed(web.ID) || !allowed("time-apagado") {
		t.Fatal("a organização permitiu, e o time a segue")
	}
	if _, err := s.Update(ctx, e.Admin, web.ID, "Web", teams.PolicyChange{NoBoardMovers: new(true)}, ""); err != nil {
		t.Fatal(err)
	}
	if !allowed("") || allowed(web.ID) {
		t.Fatal("o time recusou para si")
	}
	if _, err := s.Update(ctx, e.Admin, web.ID, "Web", teams.PolicyChange{BoardMovers: new(true)}, ""); !errors.Is(err, cp.ErrInvalidInput) {
		t.Fatalf("o time não amplia: %v", err)
	}
	if _, err := s.SetOrganization(ctx, e.Admin, "Acme", teams.PolicyChange{NoBoardMovers: new(true)}, ""); !errors.Is(err, cp.ErrInvalidInput) {
		t.Fatalf("a organização usa boardMovers: %v", err)
	}
	list, _ := e.Store.PageAudit(ctx, cp.PageQuery{Limit: 100})
	text := ""
	for _, a := range list {
		text += a.Action + " " + a.Detail + "\n"
	}
	if !strings.Contains(text, "; boardMovers de herdado para true (afrouxou)") || !strings.Contains(text, "; noBoardMovers de herdado para true\n") {
		t.Fatalf("a mudança vai para a auditoria: %s", text)
	}
}

func TestRegrasDaCorrecaoDoCI(t *testing.T) {
	e := cptest.Setup(t, nil, nil)
	s, ctx := teams.New(e.Store, e.Svc, nil), context.Background()
	if _, err := s.SetOrganization(ctx, e.Admin, "Acme", teams.PolicyChange{Fix: &cp.FixRules{MaxAttempts: new(int64(9))}}, ""); !errors.Is(err, cp.ErrInvalidInput) {
		t.Errorf("limite inválido: %v", err)
	}
	if _, err := s.SetOrganization(ctx, e.Admin, "Acme", teams.PolicyChange{Fix: &cp.FixRules{MaxAttempts: new(int64(1))}}, ""); err != nil {
		t.Fatal(err)
	}
	if o, err := e.Store.Organization(ctx); err != nil || o.Policy.Fix.MaxAttempts == nil || *o.Policy.Fix.MaxAttempts != 1 {
		t.Errorf("regras: %+v %v", o.Policy.Fix, err)
	}
}

package storetest

import (
	"errors"
	"strings"
	"sync"
	"testing"

	cp "remote-agents/internal/controlplane"
)

func testVariables(t *testing.T, s cp.Store) {
	ana, _ := s.UpsertUser(ctx, cp.User{Subject: "ana", Email: "ana@x.com", Name: "Ana"})
	bia, _ := s.UpsertUser(ctx, cp.User{Subject: "bia", Email: "bia@x.com", Name: "Bia"})
	const api, site = "gitlab.example.com/acme/api", "gitlab.example.com/acme/site"
	put := func(v cp.Variable, limit int) (cp.Variable, bool, error) {
		v.SavedBy = ana.ID
		return s.PutVariable(ctx, v, limit)
	}
	must := func(_ cp.Variable, created bool, err error) {
		t.Helper()
		if err != nil || !created {
			t.Fatal(created, err)
		}
	}
	if err := errors.Join(s.CreateTeam(ctx, cp.Team{ID: "web", Name: "Web"}), s.CreateTeam(ctx, cp.Team{ID: "dados", Name: "Dados"})); err != nil {
		t.Fatal(err)
	}
	must(put(cp.Variable{ID: "b", TeamID: "web", Name: "TOKEN"}, 3))
	must(put(cp.Variable{ID: "c", TeamID: "web", Name: "TOKEN", Repo: api}, 3))
	must(put(cp.Variable{ID: "a", TeamID: "web", Name: "BANCO", Repo: site}, 3))
	must(put(cp.Variable{ID: "d", TeamID: "dados", Name: "TOKEN"}, 3))
	must(put(cp.Variable{ID: "e", OwnerID: ana.ID, Name: "TOKEN", Repo: api}, 3))
	must(put(cp.Variable{ID: "f", OwnerID: bia.ID, Name: "TOKEN", Repo: api}, 3))

	ids := func(list []cp.Variable, err error) string {
		t.Helper()
		if err != nil || list == nil {
			t.Fatal(list, err)
		}
		out := []string{}
		for _, v := range list {
			out = append(out, v.ID)
		}
		return strings.Join(out, " ")
	}
	if got := ids(s.TeamVariables(ctx, "web")); got != "a b c" {
		t.Errorf("as do time, por nome e repositório: %q", got)
	}
	if got := ids(s.OwnVariables(ctx, ana.ID)); got != "e" {
		t.Errorf("as da pessoa: %q", got)
	}
	if ids(s.OwnVariables(ctx, "")) != "" || ids(s.TeamVariables(ctx, "")) != "" {
		t.Error("sem titular, nada")
	}

	// Outra com o mesmo nome no mesmo lugar é a mesma: também no limite.
	saved, created, err := s.PutVariable(ctx, cp.Variable{ID: "z", TeamID: "web", Name: "TOKEN", Repo: api, SavedBy: bia.ID}, 3)
	if err != nil || created || saved.ID != "c" || saved.SavedBy != "" || saved.HasValue {
		t.Errorf("sem o cofre confirmar, ninguém a salvou: %+v %v %v", saved, created, err)
	}
	saved, err = s.ConfirmVariable(ctx, "c", bia.ID)
	if err != nil || !saved.HasValue || saved.SavedBy != bia.ID || saved.UpdatedAt.Before(saved.CreatedAt) {
		t.Errorf("confirmada: %+v %v", saved, err)
	}
	if again, _, err := put(cp.Variable{ID: "z", TeamID: "web", Name: "TOKEN", Repo: api}, 3); err != nil || again != saved {
		t.Errorf("pedir de novo não muda nada: %+v %v", again, err)
	}
	if got, err := s.GetVariable(ctx, "c"); err != nil || got.SavedBy != bia.ID || got.Repo != api || got.TeamID != "web" || got.OwnerID != "" {
		t.Errorf("%+v %v", got, err)
	}
	if err := s.EmptyVariable(ctx, "c"); err != nil {
		t.Fatal(err)
	}
	if got, err := s.GetVariable(ctx, "c"); err != nil || got.HasValue || got.SavedBy != bia.ID {
		t.Errorf("sem valor: %+v %v", got, err)
	}
	if _, err := s.ConfirmVariable(ctx, "nenhuma", ana.ID); !errors.Is(err, cp.ErrNotFound) || !errors.Is(s.EmptyVariable(ctx, "nenhuma"), cp.ErrNotFound) {
		t.Errorf("a que não existe: %v", err)
	}
	if _, _, err := put(cp.Variable{ID: "z", TeamID: "web", Name: "NOVA"}, 3); !errors.Is(err, cp.ErrVariableLimit) {
		t.Errorf("no limite: %v", err)
	}
	if _, _, err := put(cp.Variable{ID: "z", TeamID: "outro", Name: "NOVA"}, 3); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("time que não existe: %v", err)
	}

	if err := s.DeleteVariable(ctx, "a"); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteVariable(ctx, "a"); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("de novo: %v", err)
	}
	if _, err := s.GetVariable(ctx, "a"); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("apagada: %v", err)
	}

	// Ao mesmo tempo, o limite continua valendo.
	var wg sync.WaitGroup
	for _, name := range []string{"UM", "DOIS", "TRES", "QUATRO"} {
		wg.Go(func() { _, _, _ = put(cp.Variable{ID: "x-" + name, TeamID: "web", Name: name}, 3) })
	}
	wg.Wait()
	if list, err := s.TeamVariables(ctx, "web"); err != nil || len(list) != 3 {
		t.Errorf("%d variáveis, %v", len(list), err)
	}

	if err := s.DeleteTeam(ctx, "web"); err != nil {
		t.Fatal(err)
	}
	if ids(s.TeamVariables(ctx, "web")) != "" || ids(s.TeamVariables(ctx, "dados")) != "d" {
		t.Error("as do time vão com ele, e só elas")
	}
}

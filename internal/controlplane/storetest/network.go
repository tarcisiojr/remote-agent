package storetest

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	cp "remote-agents/internal/controlplane"
)

func testNetworkLists(t *testing.T, s cp.Store) {
	t.Helper()
	ctx := context.Background()
	at := time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC)
	ana, err := s.UpsertUser(ctx, cp.User{Subject: "a", Email: "ana@x.com", Name: "Ana"})
	if err != nil {
		t.Fatal(err)
	}
	narrowed := func(want bool) {
		t.Helper()
		if got, err := s.NetworkNarrowed(ctx, at); err != nil || got != want {
			t.Fatalf("NetworkNarrowed = %v %v, esperado %v", got, err, want)
		}
	}
	narrowed(false)
	if l, err := s.NetworkList(ctx, "linux"); err != nil || l != nil {
		t.Fatalf("sem lista: %+v %v", l, err)
	}

	// Uma lista vazia existe: é nenhum destino, e não os da organização.
	saved, err := s.PutNetworkList(ctx, cp.NetworkList{BlueprintID: "linux", UpdatedBy: "Ana", UpdatedAt: at})
	if err != nil || saved.Revision != 1 || saved.Hosts == nil {
		t.Fatalf("criar: %+v %v", saved, err)
	}
	narrowed(true)
	if l, err := s.NetworkList(ctx, "linux"); err != nil || l == nil || l.Hosts == nil || len(l.Hosts) != 0 || l.UpdatedBy != "Ana" || !l.UpdatedAt.Equal(at) {
		t.Fatalf("vazia: %+v %v", l, err)
	}
	if _, err := s.PutNetworkList(ctx, cp.NetworkList{BlueprintID: "linux"}); !errors.Is(err, cp.ErrConflict) {
		t.Fatalf("criar a que já existe: %v", err)
	}
	saved.Hosts = []string{"pypi.org", ".exemplo.com"}
	if saved, err = s.PutNetworkList(ctx, saved); err != nil || saved.Revision != 2 || len(saved.Hosts) != 2 {
		t.Fatalf("mudar: %+v %v", saved, err)
	}
	if _, err := s.PutNetworkList(ctx, cp.NetworkList{BlueprintID: "linux", Revision: 1}); !errors.Is(err, cp.ErrConflict) {
		t.Fatalf("revisão velha: %v", err)
	}
	if err := s.DeleteNetworkList(ctx, "linux", 1); !errors.Is(err, cp.ErrConflict) {
		t.Fatalf("apagar a revisão velha: %v", err)
	}
	// De várias gravações sobre a mesma revisão, só uma vale.
	var won sync.Map
	var all sync.WaitGroup
	for i := range 8 {
		all.Go(func() {
			if _, err := s.PutNetworkList(ctx, saved); err == nil {
				won.Store(i, true)
			} else if !errors.Is(err, cp.ErrConflict) {
				t.Errorf("gravar junto: %v", err)
			}
		})
	}
	all.Wait()
	winners := 0
	won.Range(func(any, any) bool { winners++; return true })
	if winners != 1 {
		t.Fatalf("%d gravações valeram", winners)
	}
	if err := s.DeleteNetworkList(ctx, "linux", 3); err != nil {
		t.Fatal(err)
	}
	narrowed(false)

	testNetworkIdentity(t, s, at)
	testNetworkLimit(t, s, ana.ID)
}

func testNetworkIdentity(t *testing.T, s cp.Store, at time.Time) {
	t.Helper()
	ctx := context.Background()
	if i, err := s.NetworkIdentity(ctx); err != nil || i.State != cp.IdentityUnknown {
		t.Fatalf("antes de qualquer tráfego: %+v %v", i, err)
	}
	for _, state := range []string{cp.IdentityFailing, cp.IdentityOK} {
		if err := s.SetNetworkIdentity(ctx, cp.NetworkIdentity{State: state, CheckedAt: at}); err != nil {
			t.Fatal(err)
		}
		if i, err := s.NetworkIdentity(ctx); err != nil || i.State != state || !i.CheckedAt.Equal(at) {
			t.Fatalf("%s: %+v %v", state, i, err)
		}
	}
}

// testNetworkLimit confere o limite das sandboxes e o que sobra delas quando o
// blueprint é apagado.
func testNetworkLimit(t *testing.T, s cp.Store, owner string) {
	t.Helper()
	ctx := context.Background()
	create := func(id, blueprint string, limit []string) {
		t.Helper()
		if err := s.CreateSandbox(ctx, cp.Sandbox{ID: id, OwnerID: owner, Blueprint: blueprint, State: cp.StateRunning, NetworkLimit: limit}, cp.Quota{}); err != nil {
			t.Fatal(err)
		}
	}
	limit := func(id string, want []string) {
		t.Helper()
		sb, err := s.GetSandbox(ctx, id)
		if err != nil || (sb.NetworkLimit == nil) != (want == nil) || !slices.Equal(sb.NetworkLimit, want) {
			t.Fatalf("limite de %s: %#v %v, esperado %#v", id, sb.NetworkLimit, err, want)
		}
	}
	for _, b := range []cp.Blueprint{
		{ID: "bp-lista", Name: "a", CreatedBy: owner, Network: []string{".exemplo.com"}},
		{ID: "bp-vazia", Name: "b", CreatedBy: owner, Network: []string{}},
		{ID: "bp-livre", Name: "c", CreatedBy: owner},
	} {
		if err := s.CreateBlueprint(ctx, b); err != nil {
			t.Fatal(err)
		}
	}
	if l, err := s.NetworkList(ctx, "bp-lista"); err != nil || l == nil || l.Revision != 1 || !slices.Equal(l.Hosts, []string{".exemplo.com"}) {
		t.Fatalf("o blueprint nasce com a lista: %+v %v", l, err)
	}
	if l, err := s.NetworkList(ctx, "bp-vazia"); err != nil || l == nil || len(l.Hosts) != 0 {
		t.Fatalf("e com a vazia: %+v %v", l, err)
	}
	if l, err := s.NetworkList(ctx, "bp-livre"); err != nil || l != nil {
		t.Fatalf("ou sem nenhuma: %+v %v", l, err)
	}

	create("sbx-rede-1", "bp-lista", nil)
	create("sbx-rede-2", "bp-lista", []string{"api.exemplo.com", "pypi.org"})
	create("sbx-rede-3", "bp-lista", []string{})
	create("sbx-rede-4", "bp-livre", nil)
	limit("sbx-rede-1", nil)
	limit("sbx-rede-3", []string{})
	for _, id := range []string{"bp-lista", "bp-vazia", "bp-livre"} {
		if err := s.DeleteBlueprint(ctx, id); err != nil {
			t.Fatal(err)
		}
		if l, err := s.NetworkList(ctx, id); err != nil || l != nil {
			t.Fatalf("a lista vai junto: %+v %v", l, err)
		}
	}
	// Quem ficou sem blueprint não passa a alcançar mais.
	limit("sbx-rede-1", []string{".exemplo.com"})
	limit("sbx-rede-2", []string{"api.exemplo.com"})
	limit("sbx-rede-3", []string{})
	limit("sbx-rede-4", nil)
	if on, err := s.NetworkNarrowed(ctx, time.Now()); err != nil || !on {
		t.Fatalf("um limite também restringe: %v %v", on, err)
	}
	if err := s.DeleteBlueprint(ctx, "bp-lista"); !errors.Is(err, cp.ErrNotFound) {
		t.Fatalf("apagar de novo: %v", err)
	}
}

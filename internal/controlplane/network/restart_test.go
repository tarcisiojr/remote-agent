package network

import (
	"errors"
	"testing"

	cp "remote-agents/internal/controlplane"
)

// restarted é o serviço depois de um reinício: o mesmo banco, antes da primeira sincronia.
func (w *world) restarted() *Service {
	s := New(w.store, w.audit, quiet)
	s.Agents, s.Blueprints, s.directory = w.Agents, w.Blueprints, w.directory
	return s
}

func TestReinicioNaoCalculaSemOsDestinosDaInstalacao(t *testing.T) {
	w := newWorld(t)
	ctx := t.Context()
	w.sandbox(t, "sbx-livre", "bp-b", "10.0.0.1", nil)
	closed := w.sandbox(t, "sbx-restrita", "bp-a", "10.0.0.2", nil)
	w.restrict(t, "bp-a", "pypi.org")
	before, err := w.Caller(ctx, "10.0.0.1")
	if err != nil {
		t.Fatal(err)
	}

	w.Service = w.restarted()
	for name, op := range map[string]func() error{
		// Com um erro, o proxy usa a última resposta em vez de fechar a rede.
		"Caller":       func() error { _, err := w.Caller(ctx, "10.0.0.1"); return err },
		"MoveLimit":    func() error { _, _, err := w.MoveLimit(ctx, closed, "bp-b"); return err },
		"SandboxHosts": func() error { _, err := w.SandboxHosts(ctx, closed); return err },
		"List":         func() error { _, err := w.List(ctx, dev, "bp-a"); return err },
		"SetList":      func() error { _, err := w.SetList(ctx, dev, "bp-b", ListRequest{Hosts: []string{}}); return err },
		"Hosts":        func() error { _, err := w.Hosts(ctx); return err },
		"Blocks":       func() error { _, err := w.Blocks(ctx); return err },
		"Allow":        func() error { _, err := w.Allow(ctx, admin, "exemplo.com"); return err },
		"Remove":       func() error { return w.Remove(ctx, admin, "pypi.org") },
	} {
		if err := op(); !errors.Is(err, ErrNotReady) {
			t.Errorf("%s antes da sincronia: %v", name, err)
		}
	}

	w.sync(t)
	w.allows(t, "10.0.0.1", before.Allow...)
	if limit, widens, err := w.MoveLimit(ctx, closed, "bp-b"); err != nil || !widens || len(limit.Hosts) != 1 {
		t.Fatalf("a troca perdeu o limite: %v %v %v", limit, widens, err)
	}
}

// Uma instalação sem nenhum destino próprio é diferente de uma que ainda não os disse.
func TestInstalacaoSemDestinos(t *testing.T) {
	w := newWorld(t)
	w.setInstallation(nil)
	w.sandbox(t, "sbx-a", "bp-a", "10.0.0.1", nil)
	w.allows(t, "10.0.0.1", w.agents.Running...)
}

func TestPrazosAntesDaSincronia(t *testing.T) {
	o := newOffice(t)
	o.ask(t, o.bia, "bp-api", "a.example.com")
	fresh := o.restarted()
	fresh.now = o.now
	if err := fresh.Maintain(t.Context()); err != nil {
		t.Fatalf("a rotina não falha ao iniciar: %v", err)
	}
	if list, err := o.store.NetworkRequests(t.Context(), cp.NetworkRequestFilter{Status: cp.RequestPending}); err != nil || len(list) != 1 {
		t.Fatalf("o pedido segue à espera: %v %v", list, err)
	}
}

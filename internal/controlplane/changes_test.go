package controlplane_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/cptest"
)

// statusErr imita a recusa do Relay, com o status HTTP.
type statusErr int

func (e statusErr) Error() string   { return "recusado" }
func (e statusErr) HTTPStatus() int { return int(e) }

// workspaceStub responde as mudanças como o Relay.
type workspaceStub struct {
	data string
	err  error
	path string
}

func (w *workspaceStub) Workspace(_ context.Context, _, path string, out any) error {
	w.path = path
	if w.err != nil {
		return w.err
	}
	return json.Unmarshal([]byte(w.data), out)
}

func TestMudancasDaSandbox(t *testing.T) {
	ctx := context.Background()
	e := cptest.Setup(t, nil, nil)
	sb := cptest.RunningSandbox(t, e)
	if _, err := e.Svc.Changes(ctx, e.Ana, sb.ID, ""); !errors.Is(err, cp.ErrConflict) {
		t.Fatalf("sem o Relay ligado: %v", err)
	}
	stub := &workspaceStub{data: `{"repo":true}`}
	e.Svc.UseWorkspace(stub)
	if got, err := e.Svc.Changes(ctx, e.Ana, sb.ID, "a.go"); err != nil || string(got) != `{"repo":true}` || stub.path != "a.go" {
		t.Fatalf("mudanças: %s %v %q", got, err, stub.path)
	}
	if _, err := e.Svc.Changes(ctx, e.Bia, sb.ID, ""); !errors.Is(err, cp.ErrNotFound) {
		t.Fatalf("de outra pessoa: %v", err)
	}
	for name, c := range map[string]struct {
		stub workspaceStub
		want error
	}{
		"arquivo que não mudou": {workspaceStub{err: statusErr(404)}, cp.ErrNotFound},
		"sandbox não responde":  {workspaceStub{err: statusErr(504)}, cp.ErrConflict},
		"agentd antigo":         {workspaceStub{data: `null`}, cp.ErrConflict},
	} {
		stub := c.stub
		e.Svc.UseWorkspace(&stub)
		if _, err := e.Svc.Changes(ctx, e.Ana, sb.ID, ""); !errors.Is(err, c.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := e.Svc.Suspend(ctx, e.Ana, sb.ID); err != nil {
		t.Fatal(err)
	}
	cptest.WaitState(t, e, sb.ID, cp.StateSuspended)
	if _, err := e.Svc.Changes(ctx, e.Ana, sb.ID, ""); !errors.Is(err, cp.ErrConflict) {
		t.Fatalf("desligada: %v", err)
	}
}

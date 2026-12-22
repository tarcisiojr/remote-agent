package storetest

import (
	"context"
	"errors"
	"testing"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/authorship"
)

func testSessionMarks(t *testing.T, s cp.Store, owner string) {
	t.Helper()
	ctx := context.Background()
	for _, id := range []string{"sbx-marca-1", "sbx-marca-2"} {
		if err := s.CreateSandbox(ctx, cp.Sandbox{ID: id, OwnerID: owner, Blueprint: "x", State: cp.StateRunning}, cp.Quota{}); err != nil {
			t.Fatal(err)
		}
	}
	full := authorship.Mark{Agent: "Claude Code", Mode: authorship.Autonomous, Trigger: authorship.ByEvent, TaskID: "tsk-1", AuthorizedBy: "Ana"}
	assisted := authorship.Mark{Agent: "OpenCode", Mode: authorship.Assisted}
	for _, m := range []cp.SessionMark{
		{SandboxID: "sbx-marca-1", Session: "s1", Mark: full},
		{SandboxID: "sbx-marca-1", Session: "s2", Mark: assisted},
		{SandboxID: "sbx-marca-2", Session: "s1", Mark: assisted},
		{SandboxID: "sbx-marca-2", Session: "s1", Mark: full}, // outra sessão com o mesmo nome
	} {
		if err := s.PutSessionMark(ctx, m); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.PutSessionMark(ctx, cp.SessionMark{SandboxID: "sbx-nenhuma", Session: "s1", Mark: assisted}); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("sandbox inexistente: %v", err)
	}
	read := func(ids ...string) map[string]authorship.Mark {
		t.Helper()
		list, err := s.SessionMarks(ctx, ids)
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]authorship.Mark{}
		for _, m := range list {
			out[m.SandboxID+"/"+m.Session] = m.Mark
		}
		return out
	}
	if got := read("sbx-marca-1", "sbx-marca-2"); len(got) != 3 || got["sbx-marca-1/s1"] != full || got["sbx-marca-1/s2"] != assisted || got["sbx-marca-2/s1"] != full {
		t.Errorf("marcas: %+v", got)
	}
	if got := read(); len(got) != 0 {
		t.Errorf("sem sandboxes: %+v", got)
	}
	if err := s.DeleteSandbox(ctx, "sbx-marca-1"); err != nil {
		t.Fatal(err)
	}
	if got := read("sbx-marca-1"); len(got) != 0 {
		t.Errorf("a marca sai com a sandbox: %+v", got)
	}
	_ = s.DeleteSandbox(ctx, "sbx-marca-2")
}

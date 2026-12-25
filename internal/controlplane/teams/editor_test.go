package teams_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/cptest"
	"remote-agents/internal/controlplane/teams"
)

func TestPrazoDoEditorEhConferidoAoMudarARegra(t *testing.T) {
	ctx := context.Background()
	e := cptest.Setup(t, nil, nil)
	e.Team(t, "web", map[*cp.User]cp.TeamRole{&e.Ana: cp.TeamMaintainer})
	s := teams.New(e.Store, e.Svc, cptest.NoAccounts{})
	for _, seconds := range []int64{-5, 0, 1, cp.MaxEditorSeconds + 1, 31536000} {
		change := teams.PolicyChange{Sandbox: &cp.SandboxRules{EditorSeconds: &seconds}}
		if _, err := s.SetOrganization(ctx, e.Admin, "Acme", change, ""); !errors.Is(err, cp.ErrInvalidInput) {
			t.Errorf("organização, %d: %v", seconds, err)
		}
		if _, err := s.Update(ctx, e.Admin, "web", "web", change, ""); !errors.Is(err, cp.ErrInvalidInput) {
			t.Errorf("time, %d: %v", seconds, err)
		}
	}
}

// Um script de antes do editor manda o grupo sem os campos dele, e não reabre o time.
func TestQuemNaoConheceOEditorNaoOReabre(t *testing.T) {
	ctx := context.Background()
	e := cptest.Setup(t, nil, nil)
	e.Team(t, "web", map[*cp.User]cp.TeamRole{&e.Ana: cp.TeamMaintainer})
	s := teams.New(e.Store, e.Svc, cptest.NoAccounts{})
	send := func(body string) cp.SandboxRules {
		t.Helper()
		var change teams.PolicyChange
		if err := json.Unmarshal([]byte(body), &change); err != nil {
			t.Fatal(err)
		}
		if _, err := s.Update(ctx, e.Admin, "web", "web", change, ""); err != nil {
			t.Fatal(err)
		}
		team, err := e.Store.GetTeam(ctx, "web")
		if err != nil {
			t.Fatal(err)
		}
		return team.Policy.Sandbox
	}
	send(`{"sandbox":{"editor":false,"editorSeconds":900,"preview":false}}`)
	if got := send(`{"sandbox":{"docker":false}}`); got.Editor == nil || *got.Editor || got.EditorSeconds == nil || *got.EditorSeconds != 900 || *got.Docker || got.Preview != nil {
		t.Errorf("sem os campos: %+v", got)
	}
	if got := send(`{"sandbox":{"editor":null}}`); got.Editor != nil || got.EditorSeconds == nil {
		t.Errorf("null volta a herdar: %+v", got)
	}
	if got := send(`{"sandbox":{"editorSeconds":null}}`); got.EditorSeconds != nil {
		t.Errorf("null volta a herdar: %+v", got)
	}
	send(`{"sandbox":{"webEditor":false,"webEditorSeconds":900,"webEditorMemoryMb":1024}}`)
	if got := send(`{"sandbox":{"editor":false}}`); got.WebEditor == nil || *got.WebEditor || got.WebEditorSeconds == nil || *got.WebEditorSeconds != 900 || got.WebEditorMemoryMB == nil || *got.WebEditorMemoryMB != 1024 {
		t.Errorf("o editor no navegador também fica: %+v", got)
	}
	if got := send(`{"sandbox":{"webEditor":null,"webEditorSeconds":null,"webEditorMemoryMb":null}}`); got.WebEditor != nil || got.WebEditorSeconds != nil || got.WebEditorMemoryMB != nil || got.Editor == nil {
		t.Errorf("null volta a herdar: %+v", got)
	}
	for _, body := range []string{`{"sandbox":{"nao":1}}`, `{"nao":1}`, `{"sandbox":1}`} {
		if err := json.Unmarshal([]byte(body), new(teams.PolicyChange)); err == nil {
			t.Errorf("aceitou %s", body)
		}
	}
}

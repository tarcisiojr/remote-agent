package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/sharing"
	"remote-agents/internal/protocol"
)

// sentWork é uma sandbox com o branch enviado; o commit muda quando o teste quer.
type sentWork struct{ commit string }

func (w sentWork) Workspace(_ context.Context, _, _ string, out any) error {
	raw, _ := json.Marshal(protocol.Changes{Repo: true, Branch: "login", Sent: &w.commit, Origin: "https://git.example.com/acme/loja", Unsent: &protocol.Unsent{Files: 1}})
	return json.Unmarshal(raw, out)
}

func TestPassarOTrabalhoPelaAPI(t *testing.T) {
	s := newSharedScene(t)
	ctx := context.Background()
	commit := strings.Repeat("a1", 20)
	s.svc.UseWorkspace(sentWork{commit})
	sb := cp.Sandbox{ID: "sbx-2", OwnerID: s.anaID, TeamID: "web", Title: "Loja", RepoURL: "https://git.example.com/acme/loja", Blueprint: "linux-claude", State: cp.StateRunning, ProviderRef: "ref"}
	if err := s.store.CreateSandbox(ctx, sb, cp.Quota{}); err != nil {
		t.Fatal(err)
	}
	offer := func(email, branch, commit, more string) string {
		return `{"email":"` + email + `","branch":"` + branch + `","commit":"` + commit + `","summary":"falta o teste"` + more + `}`
	}
	const at = "/sandboxes/sbx-2/handoff"
	for code, body := range map[string]string{
		"unsent_work":     offer("bia@x.com", "login", commit, ""),
		"branch_changed":  offer("bia@x.com", "outro", commit, ""),
		"invalid_request": offer("ninguem@x.com", "login", commit, `,"leaveUnsent":true`),
	} {
		want := http.StatusConflict
		if code == "invalid_request" {
			want = http.StatusUnprocessableEntity
		}
		if got := s.call(s.ana, http.MethodPost, at, body, want); code != "invalid_request" && !strings.Contains(got, `"code":"`+code+`"`) {
			t.Errorf("%s: %s", code, got)
		}
	}
	s.svc.UseWorkspace(sentWork{})
	if got := s.call(s.ana, http.MethodPost, at, offer("bia@x.com", "login", commit, ""), http.StatusConflict); !strings.Contains(got, `"code":"branch_not_sent"`) {
		t.Errorf("branch que o servidor não tem: %s", got)
	}
	s.svc.UseWorkspace(sentWork{commit})
	var made sharing.Offer
	_ = json.Unmarshal([]byte(s.call(s.ana, http.MethodPost, at, offer("bia@x.com", "login", commit, `,"leaveUnsent":true`), http.StatusCreated)), &made)
	if got := s.call(s.ana, http.MethodPost, at, offer("bia@x.com", "login", commit, `,"leaveUnsent":true`), http.StatusConflict); !strings.Contains(got, `"code":"handoff_pending"`) {
		t.Errorf("segunda oferta: %s", got)
	}
	if got := s.call(s.ana, http.MethodGet, at, "", http.StatusOK); !strings.Contains(got, made.ID) || !strings.Contains(got, `"handoff":{"value":true`) {
		t.Errorf("como a dona vê: %s", got)
	}
	if got := s.call(s.bia, http.MethodGet, "/handoffs", "", http.StatusOK); !strings.Contains(got, made.ID) || !strings.Contains(got, "falta o teste") || strings.Contains(got, "sbx-2") {
		t.Errorf("como a Bia vê: %s", got)
	}

	// Quem recebe não escolhe o repositório nem o branch.
	accept := "/handoffs/" + made.ID + "/accept"
	for _, extra := range []string{`{"repoUrl":"https://git.example.com/acme/outro"}`, `{"branch":"main"}`, `{"handoff":{}}`} {
		s.call(s.bia, http.MethodPost, accept, extra, http.StatusBadRequest)
	}
	s.call(s.bia, http.MethodPost, accept, `{"blueprint":"nao-existe"}`, http.StatusUnprocessableEntity)
	s.call(s.ana, http.MethodPost, accept, `{}`, http.StatusNotFound)
	var mine cp.Sandbox
	_ = json.Unmarshal([]byte(s.call(s.bia, http.MethodPost, accept, `{}`, http.StatusAccepted)), &mine)
	s.svc.Wait()
	if mine.Branch != "login" || mine.RepoURL != sb.RepoURL || mine.TeamID != "web" || mine.OwnerID != s.biaID {
		t.Fatalf("sandbox nova: %+v", mine)
	}
	s.call(s.bia, http.MethodPost, accept, `{}`, http.StatusNotFound)
	s.call(s.bia, http.MethodPost, "/handoffs/"+made.ID+"/refuse", "", http.StatusNotFound)
	s.call(s.ana, http.MethodDelete, at, "", http.StatusNotFound)

	// A sessão começa com o resumo guardado, e não com um texto de quem pede.
	if got := s.call(s.bia, http.MethodGet, "/sandboxes/"+mine.ID+"/brief", "", http.StatusOK); !strings.Contains(got, `"fromName":"Ana"`) || !strings.Contains(got, "falta o teste") {
		t.Errorf("resumo: %s", got)
	}
	s.call(s.ana, http.MethodGet, "/sandboxes/"+mine.ID+"/brief", "", http.StatusNotFound)
	sessions := "/sandboxes/" + mine.ID + "/sessions"
	s.call(s.bia, http.MethodPost, sessions, `{"withBrief":true,"summary":"outro"}`, http.StatusBadRequest)
	s.call(s.bia, http.MethodPost, sessions, `{"withBrief":true}`, http.StatusCreated)
	s.call(s.bia, http.MethodPost, sessions, `{}`, http.StatusCreated)
	if got := s.call(s.ana, http.MethodPost, "/sandboxes/sbx-2/sessions", `{"withBrief":true}`, http.StatusUnprocessableEntity); !strings.Contains(got, "não começou de um trabalho recebido") {
		t.Errorf("sem resumo: %s", got)
	}
	s.relay.mu.Lock()
	defer s.relay.mu.Unlock()
	if got := s.relay.created; len(got) != 2 || !strings.Contains(got[0], "Este trabalho era de Ana") || !strings.Contains(got[0], "falta o teste") || strings.Contains(got[1], "falta o teste") {
		t.Errorf("sessões: %q", got)
	}
}

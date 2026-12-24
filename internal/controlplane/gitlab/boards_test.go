package gitlab

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"remote-agents/internal/controlplane/scm"
)

// boardsJSON tem dois quadros; "Doing" está nos dois.
const boardsJSON = `[
 {"name":"Desenvolvimento","lists":[{"label":{"name":"To Do"}},{"label":{"name":"Doing"}},{"label":null}]},
 {"name":"","lists":[{"label":{"name":"Doing"}},{"label":{"name":"Review"}}]}
]`

func parseBoards(t *testing.T, raw string) []board {
	t.Helper()
	var b []board
	if err := json.Unmarshal([]byte(raw), &b); err != nil {
		t.Fatal(err)
	}
	return b
}

func TestPlanMove(t *testing.T) {
	boards := parseBoards(t, boardsJSON)
	cases := []struct {
		name, column string
		issue        issueState
		want, moved  string
	}{
		{"para uma lista", "review", issueState{State: "opened", Labels: []string{"Doing", "bug"}},
			"{State: AddLabels:[Review] RemoveLabels:[Doing]}", "quadro"},
		{"lista em dois quadros", "Doing", issueState{State: "opened", Labels: []string{"To Do", "Review"}},
			"{State: AddLabels:[Doing] RemoveLabels:[To Do Review]}", "Desenvolvimento,quadro"},
		{"já está na coluna", "Doing", issueState{State: "opened", Labels: []string{"Doing"}},
			"{State: AddLabels:[] RemoveLabels:[]}", "Desenvolvimento,quadro"},
		{"reabre a fechada", "To Do", issueState{State: "closed"},
			"{State:open AddLabels:[To Do] RemoveLabels:[]}", "Desenvolvimento"},
		{"fecha", "closed", issueState{State: "opened", Labels: []string{"Doing"}},
			"{State:closed AddLabels:[] RemoveLabels:[]}", "Desenvolvimento,quadro"},
		{"já fechada", "Closed", issueState{State: "closed"},
			"{State: AddLabels:[] RemoveLabels:[]}", "Desenvolvimento,quadro"},
		{"volta a Open", "open", issueState{State: "closed", Labels: []string{"Doing", "Review", "bug"}},
			"{State:open AddLabels:[] RemoveLabels:[Doing Review]}", "Desenvolvimento,quadro"},
	}
	for _, tc := range cases {
		change, moved, err := planMove(boards, tc.issue, tc.column)
		if change.AddLabels == nil {
			change.AddLabels = []string{}
		}
		if change.RemoveLabels == nil {
			change.RemoveLabels = []string{}
		}
		if got := fmt.Sprintf("%+v", change); err != nil || got != tc.want || strings.Join(moved, ",") != tc.moved {
			t.Errorf("%s: %s %v %v", tc.name, got, moved, err)
		}
	}
	_, _, err := planMove(boards, issueState{}, "Feito")
	var col *scm.ColumnError
	if !errors.As(err, &col) || strings.Join(col.Available, ",") != "Open,To Do,Doing,Review,Closed" {
		t.Fatalf("coluna que não existe: %v", err)
	}
	if _, _, err := planMove(nil, issueState{}, "Doing"); !errors.Is(err, scm.ErrNoBoard) {
		t.Fatalf("sem quadros: %v", err)
	}
}

func TestMoveIssueNoGitLab(t *testing.T) {
	var updates []map[string]string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/boards"):
			if strings.Contains(r.URL.Path, "/vazio/") {
				_, _ = w.Write([]byte(`{"message":"falhou"}`))
				return
			}
			_, _ = w.Write([]byte(boardsJSON))
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/issues/4"):
			_, _ = w.Write([]byte(`{"state":"opened","labels":["To Do"]}`))
		case r.Method == http.MethodPut && strings.HasSuffix(r.URL.Path, "/issues/4"):
			var body map[string]string
			_ = json.NewDecoder(r.Body).Decode(&body)
			updates = append(updates, body)
			_, _ = w.Write([]byte(`{}`))
		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"message":"404 Issue Not Found"}`))
		}
	}))
	defer ts.Close()
	c, ctx := NewWithHTTP(ts.Client()), context.Background()

	moved, err := c.MoveIssue(ctx, ts.URL, "bom", "g/p", 4, "Doing")
	if err != nil || len(moved) != 2 || len(updates) != 1 || updates[0]["add_labels"] != "Doing" || updates[0]["remove_labels"] != "To Do" {
		t.Fatalf("mover = %v %v %v", moved, err, updates)
	}
	if _, err := c.MoveIssue(ctx, ts.URL, "bom", "g/p", 4, "To Do"); err != nil || len(updates) != 1 {
		t.Fatalf("já na coluna não deveria chamar o GitLab: %v %v", err, updates)
	}
	if _, err := c.MoveIssue(ctx, ts.URL, "bom", "g/p", 5, "Doing"); err == nil || !strings.Contains(err.Error(), "Issue Not Found") {
		t.Fatalf("issue que não existe: %v", err)
	}
	if _, err := c.MoveIssue(ctx, ts.URL, "bom", "g/vazio", 4, "Doing"); err == nil {
		t.Fatal("resposta inválida dos quadros deveria falhar")
	}
}

func TestPermissoesNoGitLab(t *testing.T) {
	scopes := map[string]string{"todos": `["api","read_user"]`, "repo": `["write_repository"]`, "leitura": `["read_api"]`, "granular": `[],"granular_scopes":[{"access":"personal_projects"}]`}
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		token := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		switch {
		case r.URL.Path != "/api/v4/personal_access_tokens/self":
			w.WriteHeader(http.StatusTeapot)
		case token == "antigo":
			w.WriteHeader(http.StatusNotFound)
		case token == "ruim":
			w.WriteHeader(http.StatusUnauthorized)
		default:
			_, _ = w.Write([]byte(`{"scopes":` + scopes[token] + `}`))
		}
	}))
	defer ts.Close()
	c, ctx := NewWithHTTP(ts.Client()), context.Background()
	want := map[string]string{
		"todos":   "contents=granted merge_requests=granted issues=granted boards=granted",
		"repo":    "contents=granted merge_requests=missing issues=missing boards=missing",
		"leitura": "contents=missing merge_requests=missing issues=missing boards=missing",
		"antigo":  "contents=unknown merge_requests=unknown issues=unknown boards=unknown",
		// As permissões do granular não estão em scopes: vazio não quer dizer que faltam.
		"granular": "contents=unknown merge_requests=unknown issues=unknown boards=unknown",
	}
	for token, w := range want {
		r, err := c.Permissions(ctx, ts.URL, token, nil)
		parts := []string{}
		for _, p := range r.Permissions {
			parts = append(parts, p.Key+"="+p.State)
		}
		if err != nil || strings.Join(parts, " ") != w {
			t.Errorf("%s: %v %v", token, parts, err)
		}
	}
	if _, err := c.Permissions(ctx, ts.URL, "ruim", nil); !errors.Is(err, scm.ErrUnauthorized) {
		t.Fatalf("token ruim: %v", err)
	}
}

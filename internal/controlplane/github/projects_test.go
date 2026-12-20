package github

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"remote-agents/internal/controlplane/scm"
)

// projectsServer responde como a API GraphQL do GitHub Enterprise. items é o
// JSON dos cartões da issue; moves recebe as opções escolhidas.
func projectsServer(t *testing.T, items string, moves *[]string) *httptest.Server {
	t.Helper()
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/graphql" || r.Header.Get("Authorization") != "Bearer bom" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		var req struct {
			Query     string         `json:"query"`
			Variables map[string]any `json:"variables"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		if strings.HasPrefix(req.Query, "mutation") {
			*moves = append(*moves, req.Variables["project"].(string)+"="+req.Variables["option"].(string))
			_, _ = w.Write([]byte(`{"data":{"updateProjectV2ItemFieldValue":{"projectV2Item":{"id":"i"}}}}`))
			return
		}
		if req.Variables["owner"] != "dono" || req.Variables["number"] != float64(7) {
			_, _ = w.Write([]byte(`{"data":{"repository":null},"errors":[{"type":"NOT_FOUND","message":"Could not resolve"}]}`))
			return
		}
		_, _ = w.Write([]byte(`{"data":{"repository":{"issue":{"projectItems":{"nodes":` + items + `}}}}}`))
	}))
	t.Cleanup(ts.Close)
	return ts
}

const twoProjects = `[
 {"id":"it1","project":{"id":"p1","title":"Sprint","field":{"id":"f1","options":[{"id":"o1","name":"Todo"},{"id":"o2","name":"Em revisão"}]}}},
 {"id":"it2","project":{"id":"p2","title":"Roadmap","field":{"id":"f2","options":[{"id":"o3","name":"Planejado"}]}}},
 {"id":"it3","project":{"id":"p3","title":"Sem status","field":null}}
]`

func TestMoveIssueNoGitHubProjects(t *testing.T) {
	var moves []string
	ts := projectsServer(t, twoProjects, &moves)
	c, ctx := NewWithHTTP(ts.Client()), context.Background()

	moved, err := c.MoveIssue(ctx, ts.URL, "bom", "dono/api", 7, " em REVISÃO ")
	if err != nil || len(moved) != 1 || moved[0] != "Sprint" || len(moves) != 1 || moves[0] != "p1=o2" {
		t.Fatalf("mover = %v, %v, %v", moved, err, moves)
	}
	_, err = c.MoveIssue(ctx, ts.URL, "bom", "dono/api", 7, "Feito")
	var col *scm.ColumnError
	if !errors.As(err, &col) || strings.Join(col.Available, ",") != "Todo,Em revisão,Planejado" {
		t.Fatalf("coluna que não existe deveria listar as que existem: %v", err)
	}
	if !strings.Contains(err.Error(), `"Feito" não existe; as colunas são: Todo, Em revisão, Planejado`) {
		t.Fatalf("mensagem: %v", err)
	}
	if _, err := c.MoveIssue(ctx, ts.URL, "bom", "outro/api", 7, "Todo"); err == nil || !strings.Contains(err.Error(), "Could not resolve") {
		t.Fatalf("erro GraphQL deveria aparecer: %v", err)
	}
	if _, err := c.MoveIssue(ctx, ts.URL, "bom", "invalido", 7, "Todo"); err == nil || !strings.Contains(err.Error(), "dono/repositório") {
		t.Fatalf("repositório inválido: %v", err)
	}
	if _, err := c.MoveIssue(ctx, ts.URL, "ruim", "dono/api", 7, "Todo"); err == nil {
		t.Fatal("token ruim deveria falhar")
	}
}

func TestMoveIssueSemQuadro(t *testing.T) {
	var moves []string
	ts := projectsServer(t, `[]`, &moves)
	_, err := NewWithHTTP(ts.Client()).MoveIssue(context.Background(), ts.URL, "bom", "dono/api", 7, "Todo")
	if !errors.Is(err, scm.ErrNoBoard) {
		t.Fatalf("issue fora de projetos: %v", err)
	}
}

func TestMoveIssueIssueQueNaoExiste(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"data":{"repository":{"issue":null}}}`))
	}))
	defer ts.Close()
	_, err := NewWithHTTP(ts.Client()).MoveIssue(context.Background(), ts.URL, "bom", "dono/api", 9, "Todo")
	if err == nil || !strings.Contains(err.Error(), "#9 não encontrada") {
		t.Fatalf("issue que não existe: %v", err)
	}
}

func TestMoveIssueFalhaAoMover(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct{ Query string }
		_ = json.NewDecoder(r.Body).Decode(&req)
		if strings.HasPrefix(req.Query, "mutation") {
			_, _ = w.Write([]byte(`{"errors":[{"type":"INSUFFICIENT_SCOPES","message":"Your token has not been granted the required scopes"}]}`))
			return
		}
		_, _ = w.Write([]byte(`{"data":{"repository":{"issue":{"projectItems":{"nodes":` + twoProjects + `}}}}}`))
	}))
	defer ts.Close()
	_, err := NewWithHTTP(ts.Client()).MoveIssue(context.Background(), ts.URL, "bom", "dono/api", 7, "Todo")
	if !errors.Is(err, scm.ErrUnauthorized) || !strings.Contains(err.Error(), "required scopes") {
		t.Fatalf("falta de escopo deveria virar ErrUnauthorized: %v", err)
	}
}

func TestGraphqlURL(t *testing.T) {
	if got := graphqlURL("https://github.com"); got != "https://api.github.com/graphql" {
		t.Fatalf("público: %s", got)
	}
	if got := graphqlURL("https://git.empresa.com/"); got != "https://git.empresa.com/api/graphql" {
		t.Fatalf("Enterprise: %s", got)
	}
}

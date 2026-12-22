package github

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

const (
	sprint     = `"id":"PVT_1","title":"Sprint","url":"https://github.com/orgs/acme/projects/1","closed":false,"field":{"id":"F","options":[{"id":"a","name":"Fila"},{"id":"b","name":"Fazendo"}]}`
	emptyBoard = `"id":"PVT_2","title":"Sem Status","url":"u","closed":false,"field":null`
)

// graph é um GitHub cuja API GraphQL responde por trecho da consulta.
func graph(t *testing.T, answers map[string]string, vars *[]map[string]any) (*Client, string) {
	t.Helper()
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Query     string         `json:"query"`
			Variables map[string]any `json:"variables"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		if vars != nil {
			*vars = append(*vars, req.Variables)
		}
		for part, answer := range answers {
			if strings.Contains(req.Query, part) {
				if after, _ := req.Variables["after"].(string); after != "" {
					answer = answers["página "+after]
				}
				_, _ = w.Write([]byte(answer))
				return
			}
		}
		t.Errorf("consulta sem resposta: %s", req.Query)
	}))
	t.Cleanup(ts.Close)
	return NewWithHTTP(ts.Client()), ts.URL
}

func refusal(kind, text string) string {
	return fmt.Sprintf(`{"data":null,"errors":[{"type":%q,"message":%q}]}`, kind, text)
}

func TestQuadrosDoGitHub(t *testing.T) {
	const linked, owned = "repository(owner", "repositoryOwner"
	ctx := context.Background()
	list := func(answers map[string]string) (string, error) {
		c, base := graph(t, answers, nil)
		boards, err := c.Boards(ctx, base, "t", "acme/api")
		names := []string{}
		for _, b := range boards {
			names = append(names, fmt.Sprintf("%s(%d)", b.Name, len(b.Columns)))
		}
		return strings.Join(names, " "), err
	}
	own := `{"data":{"repositoryOwner":{"projectsV2":{"nodes":[{` + sprint + `},{` + emptyBoard + `},{"id":"PVT_3","title":"Velho","closed":true}]}}}}`
	link := `{"data":{"repository":{"projectsV2":{"nodes":[{` + sprint + `}]}}}}`
	none := `{"data":{"repository":{"projectsV2":{"nodes":[]}}}}`
	if got, err := list(map[string]string{linked: link, owned: own}); err != nil || got != "Sprint(2) Sem Status(0)" {
		t.Errorf("ligados e do dono, sem repetir nem trazer fechados: %s %v", got, err)
	}
	if got, err := list(map[string]string{linked: link, owned: refusal("FORBIDDEN", "não")}); err != nil || got != "Sprint(2)" {
		t.Errorf("sem alcance aos do dono: %s %v", got, err)
	}
	if _, err := list(map[string]string{linked: none, owned: refusal("INSUFFICIENT_SCOPES", "falta read:project")}); !errors.Is(err, scm.ErrUnauthorized) {
		t.Errorf("sem permissão: %v", err)
	}
	if _, err := list(map[string]string{linked: refusal("INSUFFICIENT_SCOPES", "falta")}); !errors.Is(err, scm.ErrUnauthorized) {
		t.Errorf("sem permissão no repositório: %v", err)
	}
	c, base := graph(t, nil, nil)
	if _, err := c.Boards(ctx, base, "t", "acme"); err == nil {
		t.Error("repositório inválido deveria falhar")
	}

	for answer, want := range map[string]error{
		`{"data":{"node":{` + sprint + `}}}`: nil,
		`{"data":{"node":null}}`:             scm.ErrBoardGone,
		refusal("NOT_FOUND", "sumiu"):        scm.ErrBoardGone,
		refusal("RATE_LIMITED", "espere"):    scm.ErrRateLimited,
	} {
		c, base := graph(t, map[string]string{"node(id": answer}, nil)
		if b, err := c.Board(ctx, base, "t", "acme/api", "PVT_1"); !errors.Is(err, want) || err == nil && len(b.Columns) != 2 {
			t.Errorf("Board com %s = %+v, %v", answer, b, err)
		}
	}
}

func cardJSON(number int, repo, option, state string, archived bool) string {
	value := "null"
	if option != "" {
		value = `{"optionId":"` + option + `"}`
	}
	return fmt.Sprintf(`{"id":"I%d","isArchived":%v,"fieldValueByName":%s,"content":{"number":%d,"state":%q,"repository":{"nameWithOwner":%q}}}`, number, archived, value, number, state, repo)
}

func TestCartoesDoGitHub(t *testing.T) {
	page := func(next string, cards ...string) string {
		return fmt.Sprintf(`{"data":{"node":{"items":{"pageInfo":{"hasNextPage":%v,"endCursor":%q},"nodes":[%s]}}}}`, next != "", next, strings.Join(cards, ","))
	}
	answers := map[string]string{
		"items(first": page("p2", cardJSON(4, "Acme/API", "a", "OPEN", false), cardJSON(5, "acme/outro", "a", "OPEN", false), cardJSON(6, "acme/api", "a", "OPEN", true), `{"id":"rascunho","content":{}}`),
		"página p2":   page("", cardJSON(2, "acme/api", "a", "OPEN", false), cardJSON(1, "acme/api", "b", "CLOSED", false), cardJSON(3, "acme/api", "", "OPEN", false)),
	}
	c, base := graph(t, answers, nil)
	ctx := context.Background()
	for column, want := range map[string]string{
		"a": "[{4 [a] false} {2 [a] false}]",
		"":  "[{4 [a] false} {2 [a] false} {1 [b] true} {3 [none] false}]",
	} {
		if cards, err := c.Cards(ctx, base, "t", "acme/api", "PVT_1", column); err != nil || fmt.Sprint(cards) != want {
			t.Errorf("Cards(%q) = %v, %v", column, cards, err)
		}
	}
	for answer, want := range map[string]error{
		`{"data":{"node":null}}`:          scm.ErrBoardGone,
		refusal("NOT_FOUND", "sumiu"):     scm.ErrBoardGone,
		refusal("RATE_LIMITED", "espere"): scm.ErrRateLimited,
	} {
		c, base := graph(t, map[string]string{"items(first": answer}, nil)
		if _, err := c.Cards(ctx, base, "t", "acme/api", "PVT_1", ""); !errors.Is(err, want) {
			t.Errorf("%s: %v", answer, err)
		}
	}
	endless := page("p2", strings.TrimSuffix(strings.Repeat(cardJSON(1, "acme/api", "a", "OPEN", false)+",", 100), ","))
	c, base = graph(t, map[string]string{"items(first": endless, "página p2": endless}, nil)
	if _, err := c.Cards(ctx, base, "t", "acme/api", "PVT_1", ""); !errors.Is(err, scm.ErrBoardTooBig) {
		t.Errorf("quadro enorme: %v", err)
	}
}

func TestMoverOCartaoDoGitHub(t *testing.T) {
	item := `{"id":"I","isArchived":false,"fieldValueByName":{"optionId":"a"},"project":{` + sprint + `}}`
	issue := func(items string) string {
		return `{"data":{"repository":{"issue":{"state":"CLOSED","projectItems":{"nodes":[` + items + `]}}}}}`
	}
	var vars []map[string]any
	c, base := graph(t, map[string]string{"projectItems": issue(item), "updateProjectV2ItemFieldValue": `{"data":{}}`}, &vars)
	ctx := context.Background()
	if card, err := c.Card(ctx, base, "t", "acme/api", "PVT_1", 4); err != nil || fmt.Sprint(card) != "{4 [a] true}" {
		t.Fatalf("Card = %v, %v", card, err)
	}
	if _, err := c.Card(ctx, base, "t", "acme/api", "PVT_9", 4); !errors.Is(err, scm.ErrNoCard) {
		t.Fatalf("fora do quadro: %v", err)
	}
	if _, err := c.Card(ctx, base, "t", "acme", "PVT_1", 4); err == nil {
		t.Fatal("repositório inválido deveria falhar")
	}
	vars = nil
	if card, err := c.PlaceCard(ctx, base, "t", "acme/api", "PVT_1", 4, "a", true); err != nil || !card.In("a") || len(vars) != 1 {
		t.Fatalf("já na coluna não deveria mover: %v %v %v", card, err, vars)
	}
	vars = nil
	if card, err := c.PlaceCard(ctx, base, "t", "acme/api", "PVT_1", 4, "b", true); err != nil || !card.In("b") || fmt.Sprint(vars[1]) != "map[field:F item:I option:b project:PVT_1]" {
		t.Fatalf("PlaceCard = %v, %v, %v", card, err, vars)
	}
	var missing *scm.ColumnError
	if _, err := c.PlaceCard(ctx, base, "t", "acme/api", "PVT_1", 4, "z", true); !errors.As(err, &missing) || strings.Join(missing.Available, ",") != "Fila,Fazendo" {
		t.Fatalf("coluna apagada: %v", err)
	}
	c, base = graph(t, map[string]string{"projectItems": issue(item), "updateProjectV2ItemFieldValue": refusal("FORBIDDEN", "não")}, nil)
	if _, err := c.PlaceCard(ctx, base, "t", "acme/api", "PVT_1", 4, "b", true); !errors.Is(err, scm.ErrUnauthorized) {
		t.Fatalf("sem permissão: %v", err)
	}
	c, base = graph(t, map[string]string{"projectItems": refusal("RATE_LIMITED", "espere")}, nil)
	if _, err := c.Card(ctx, base, "t", "acme/api", "PVT_1", 4); !errors.Is(err, scm.ErrRateLimited) {
		t.Fatalf("limite de uso: %v", err)
	}
}

func TestQuemMoveuNoGitHub(t *testing.T) {
	moved := func(login, status, board string, automated bool) string {
		return fmt.Sprintf(`{"__typename":"ProjectV2ItemStatusChangedEvent","actor":{"login":%q},"status":%q,"wasAutomated":%v,"project":{"id":%q}}`, login, status, automated, board)
	}
	closed := `{"__typename":"ClosedEvent","actor":{"login":"bia"}}`
	timeline := func(events ...string) string {
		return `{"data":{"repository":{"issue":{"timelineItems":{"nodes":[` + strings.Join(events, ",") + `]}}}}}`
	}
	fila := scm.Column{ID: "a", Name: "Fila"}
	for name, tc := range map[string]struct {
		answer string
		closed bool
		want   string
	}{
		"o último movimento":          {timeline(moved("eva", "Fila", "PVT_1", false), moved("ana", "Fila", "PVT_1", false), closed), false, "ana"},
		"outro quadro não conta":      {timeline(moved("ana", "Fila", "PVT_1", false), moved("eva", "Fila", "PVT_2", false)), false, "ana"},
		"já foi para outra coluna":    {timeline(moved("ana", "Fila", "PVT_1", false), moved("eva", "Fazendo", "PVT_1", false)), false, ""},
		"automação do quadro":         {timeline(moved("github-project-automation", "Fila", "PVT_1", true)), false, ""},
		"conta apagada":               {timeline(`{"__typename":"ProjectV2ItemStatusChangedEvent","actor":null,"status":"Fila","project":{"id":"PVT_1"}}`), false, ""},
		"quem fechou":                 {timeline(closed, moved("ana", "Fila", "PVT_1", false)), true, "bia"},
		"sem eventos":                 {timeline(), false, ""},
		"issue que não existe":        {`{"data":{"repository":{"issue":null}}}`, false, ""},
		"servidor que não tem evento": {refusal("", "No such type ProjectV2ItemStatusChangedEvent"), false, ""},
	} {
		c, base := graph(t, map[string]string{"timelineItems": tc.answer}, nil)
		if m, err := c.CardMover(context.Background(), base, "t", "acme/api", "PVT_1", 4, fila, tc.closed); err != nil || m.Login != tc.want {
			t.Errorf("%s: %q, %v", name, m.Login, err)
		}
	}
	// Não conseguir perguntar é diferente de ninguém saber: aí se tenta de novo.
	c, base := graph(t, map[string]string{"timelineItems": refusal("RATE_LIMITED", "espere")}, nil)
	if _, err := c.CardMover(context.Background(), base, "t", "acme/api", "PVT_1", 4, fila, false); !errors.Is(err, scm.ErrRateLimited) {
		t.Errorf("limite de uso: %v", err)
	}
	if _, err := c.CardMover(context.Background(), base, "t", "acme", "PVT_1", 4, fila, false); err == nil {
		t.Error("repositório inválido deveria falhar")
	}
}

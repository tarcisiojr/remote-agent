package gitlab

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"remote-agents/internal/controlplane/scm"
)

const sprintBoard = `{"id":7,"name":"Sprint","lists":[{"label":{"name":"Fila"}},{"label":{"name":"Fazendo"}},{"label":null}]}`

// boardServer é um GitLab com o quadro 7 em "acme/web/api". As issues ficam em
// issues, e cada PUT vai para updates.
func boardServer(t *testing.T, issues map[string]string, updates *[]map[string]string) (*Client, string) {
	t.Helper()
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		const project = "/api/v4/projects/acme%2Fweb%2Fapi"
		path, ok := strings.CutPrefix(r.URL.EscapedPath(), project)
		if !ok {
			t.Errorf("projeto do subgrupo errado: %s", r.URL.EscapedPath())
		}
		switch issue, one := strings.CutPrefix(path, "/issues/"); {
		case path == "/boards":
			_, _ = w.Write([]byte("[" + sprintBoard + "]"))
		case path == "/boards/7":
			_, _ = w.Write([]byte(sprintBoard))
		case one && issues[issue] != "":
			if r.Method == http.MethodPut {
				var body map[string]string
				_ = json.NewDecoder(r.Body).Decode(&body)
				*updates = append(*updates, body)
			}
			_, _ = w.Write([]byte(issues[issue]))
		case path == "/issues":
			q := r.URL.Query()
			if q.Get("labels") == "cheia" {
				_, _ = w.Write([]byte("[" + strings.TrimSuffix(strings.Repeat(`{"iid":1,"state":"opened"},`, cardsPage), ",") + "]"))
				return
			}
			if q.Get("order_by") != "relative_position" || q.Get("state") != "opened" {
				t.Errorf("a ordem deve ser a do quadro: %v", q)
			}
			_, _ = w.Write([]byte(`[{"iid":9,"state":"opened","labels":["Fila"]},{"iid":3,"state":"opened","labels":["Fila","Fazendo"]},{"iid":5,"state":"opened","labels":["bug"]}]`))
		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"message":"404 Not found"}`))
		}
	}))
	t.Cleanup(ts.Close)
	return NewWithHTTP(ts.Client()), ts.URL
}

func TestQuadrosDoGitLab(t *testing.T) {
	c, base := boardServer(t, nil, nil)
	ctx := context.Background()
	want := scm.Board{ID: "7", Name: "Sprint", URL: base + "/acme/web/api/-/boards/7", Columns: []scm.Column{
		{ID: "state:open", Name: "Open"}, {ID: "label:Fila", Name: "Fila"}, {ID: "label:Fazendo", Name: "Fazendo"}, {ID: "state:closed", Name: "Closed"},
	}}
	if list, err := c.Boards(ctx, base, "t", "acme/web/api"); err != nil || len(list) != 1 || !reflect.DeepEqual(list[0], want) {
		t.Fatalf("Boards = %+v, %v", list, err)
	}
	if b, err := c.Board(ctx, base, "t", "acme/web/api", "7"); err != nil || !reflect.DeepEqual(b, want) {
		t.Fatalf("Board = %+v, %v", b, err)
	}
	if _, err := c.Board(ctx, base, "t", "acme/web/api", "8"); !errors.Is(err, scm.ErrBoardGone) {
		t.Fatalf("quadro apagado: %v", err)
	}
	for column, ids := range map[string]string{"label:Fila": "[9 3]", "state:open": "[5]", "": "[9 3 5]"} {
		cards, err := c.Cards(ctx, base, "t", "acme/web/api", "7", column)
		got := []int{}
		for _, card := range cards {
			got = append(got, card.IID)
		}
		if err != nil || fmt.Sprint(got) != ids {
			t.Errorf("Cards(%q) = %v, %v", column, got, err)
		}
	}
	if _, err := c.Cards(ctx, base, "t", "acme/web/api", "7", "label:cheia"); !errors.Is(err, scm.ErrBoardTooBig) {
		t.Errorf("quadro enorme: %v", err)
	}
	if _, err := c.Cards(ctx, base, "t", "acme/web/api", "8", ""); !errors.Is(err, scm.ErrBoardGone) {
		t.Errorf("cartões de um quadro apagado: %v", err)
	}
	if m, err := c.CardMover(ctx, base, "t", "acme/web/api", "7", 1, scm.Column{}, false); err != nil || m.Login != "" {
		t.Errorf("CardMover = %+v, %v", m, err)
	}
}

func TestCartaoDoGitLab(t *testing.T) {
	updates := []map[string]string{}
	c, base := boardServer(t, map[string]string{
		"1": `{"iid":1,"state":"opened","labels":["Fila","bug"]}`,
		"2": `{"iid":2,"state":"closed","labels":["Fazendo"]}`,
	}, &updates)
	ctx := context.Background()
	if card, err := c.Card(ctx, base, "t", "acme/web/api", "7", 1); err != nil || !card.In("label:Fila") || card.Closed {
		t.Fatalf("Card = %+v, %v", card, err)
	}
	if card, _ := c.Card(ctx, base, "t", "acme/web/api", "7", 2); !card.In("state:closed") || !card.Closed {
		t.Fatalf("a fechada fica em Closed: %+v", card)
	}
	if _, err := c.Card(ctx, base, "t", "acme/web/api", "7", 3); !errors.Is(err, scm.ErrNoCard) {
		t.Fatalf("issue que não existe: %v", err)
	}
	if _, err := c.Card(ctx, base, "t", "acme/web/api", "8", 1); !errors.Is(err, scm.ErrBoardGone) {
		t.Fatalf("quadro que não existe: %v", err)
	}

	place := func(iid int, column string, reopen bool) string {
		t.Helper()
		updates = updates[:0]
		card, err := c.PlaceCard(ctx, base, "t", "acme/web/api", "7", iid, column, reopen)
		return fmt.Sprint(card.Columns, updates, err)
	}
	for _, tc := range []struct {
		iid    int
		column string
		reopen bool
		want   string
	}{
		{1, "label:Fazendo", true, "[label:Fazendo] [map[add_labels:Fazendo remove_labels:Fila]] <nil>"},
		{1, "label:Fila", true, "[label:Fila] [] <nil>"},
		{1, "state:closed", true, "[state:closed] [map[state_event:close]] <nil>"},
		{2, "label:Fila", true, "[label:Fila] [map[add_labels:Fila remove_labels:Fazendo state_event:reopen]] <nil>"},
		{2, "label:Fila", false, "[state:closed] [map[add_labels:Fila remove_labels:Fazendo]] <nil>"},
		{2, "state:closed", false, "[state:closed] [] <nil>"},
		{1, "label:Feito", true, `[] [] a coluna "Feito" não existe; as colunas são: Open, Fila, Fazendo, Closed`},
	} {
		if got := place(tc.iid, tc.column, tc.reopen); got != tc.want {
			t.Errorf("PlaceCard(%d, %s, %v) = %s", tc.iid, tc.column, tc.reopen, got)
		}
	}
	if got := place(3, "label:Fila", true); !strings.Contains(got, scm.ErrNoCard.Error()) {
		t.Errorf("issue que não existe: %s", got)
	}
	if _, err := c.PlaceCard(ctx, base, "t", "acme/web/api", "8", 1, "label:Fila", true); !errors.Is(err, scm.ErrBoardGone) {
		t.Errorf("quadro que não existe: %v", err)
	}
}

// TestColunasDoWebhook usa o formato do exemplo da documentação do GitLab.
func TestColunasDoWebhook(t *testing.T) {
	event := func(action, labels, previous, current string) string {
		list := func(names string) string {
			out := []string{}
			for _, n := range strings.Fields(names) {
				out = append(out, `{"id":1,"title":"`+n+`","type":"ProjectLabel"}`)
			}
			return "[" + strings.Join(out, ",") + "]"
		}
		return fmt.Sprintf(`{"object_kind":"issue","event_type":"issue","user":{"id":1,"username":"ana"},"project":{"path_with_namespace":"acme/api"},
			"object_attributes":{"iid":23,"state":"opened","action":%q},"labels":%s,"changes":{"labels":{"previous":%s,"current":%s}}}`,
			action, list(labels), list(previous), list(current))
	}
	for name, tc := range map[string]struct{ body, want string }{
		"arrastada entre listas": {event("update", "Fazendo bug", "Fila bug", "Fazendo bug"), "[label:Fazendo state:open]"},
		"tirada da lista":        {event("update", "bug", "Fila bug", "bug"), "[state:open]"},
		"mudou só o título":      {event("update", "Fila", "", ""), "[]"},
		"aberta na lista":        {event("open", "Fila", "", ""), "[label:Fila state:open]"},
		"reaberta":               {event("reopen", "", "", ""), "[state:open]"},
		"fechada":                {event("close", "Fila", "", ""), "[state:closed]"},
	} {
		ev, err := parseHook(nil, []byte(tc.body))
		if err != nil {
			t.Fatal(err)
		}
		if got := fmt.Sprint(ev.(*scm.IssueEvent).Entered); got != tc.want {
			t.Errorf("%s: %s", name, got)
		}
	}
}

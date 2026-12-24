package github

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"remote-agents/internal/controlplane/scm"
)

func reviewServer(t *testing.T, replies map[string]string) (*Client, string, *[]string) {
	t.Helper()
	calls := []string{}
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		key := r.Method + " " + strings.TrimPrefix(strings.TrimPrefix(r.URL.Path, "/api/v3/repos/dono/api"), "/api")
		calls = append(calls, key+" "+string(body))
		reply, ok := replies[key]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_, _ = w.Write([]byte(reply))
	}))
	t.Cleanup(ts.Close)
	return NewWithHTTP(ts.Client()), ts.URL, &calls
}

func TestLerOPR(t *testing.T) {
	ctx := context.Background()
	c, url, _ := reviewServer(t, map[string]string{
		"GET /pulls/7":       `{"title":"T","state":"open","head":{"ref":"x","sha":"h","repo":{"full_name":"Dono/API"}},"base":{"ref":"main","sha":"b"},"user":{"login":"caio"}}`,
		"GET /pulls/8":       `{"state":"closed","head":{"ref":"x","sha":"h","repo":null},"base":{"ref":"main"}}`,
		"GET /pulls/7/files": `[{"filename":"a.go","previous_filename":"b.go","patch":"@@ -0,0 +1 @@\n+x","changes":1},{"filename":"g","changes":9000},{"filename":"foto.png"}]`,
	})
	got, err := c.GetChange(ctx, url, "t", "dono/api", 7)
	if err != nil || !got.Open || got.Fork || got.Head != "h" || got.TargetBranch != "main" || got.Ref != "refs/pull/7/head" || got.Author != "caio" {
		t.Errorf("%+v %v", got, err)
	}
	if got, err := c.GetChange(ctx, url, "t", "dono/api", 8); err != nil || got.Open || !got.Fork {
		t.Errorf("fork apagado: %+v %v", got, err)
	}
	files, err := c.ChangeFiles(ctx, url, "t", "dono/api", 7, 1000)
	if err != nil || len(files) != 3 || files[0].OldPath != "b.go" || files[1].OldPath != "g" || !files[1].Omitted || files[2].Omitted {
		t.Errorf("%+v %v", files, err)
	}
	if _, err := c.ChangeFiles(ctx, url, "t", "dono/api", 7, 5); !errors.Is(err, scm.ErrChangeTooLarge) {
		t.Errorf("limite: %v", err)
	}
	if _, err := c.ChangeFiles(ctx, url, "t", "dono/api", 9, 5); scm.StatusOf(err) != 404 {
		t.Errorf("sem o PR: %v", err)
	}
}

func TestConversasQueTravamNoGitHub(t *testing.T) {
	const none = `{"data":{"repository":{"ref":{"refUpdateRule":null,"branchProtectionRule":null}}}}`
	rule := `[{"type":"pull_request","parameters":{"required_review_thread_resolution":true}}]`
	for name, c := range map[string]struct {
		replies map[string]string
		want    bool
		fails   bool
	}{
		"nada trava":           {map[string]string{"GET /rules/branches/main": `[]`, "POST /graphql": none}, false, false},
		"conjunto de regras":   {map[string]string{"GET /rules/branches/main": rule, "POST /graphql": none}, true, false},
		"proteção clássica":    {map[string]string{"GET /rules/branches/main": `[]`, "POST /graphql": strings.Replace(none, "null", `{"requiresConversationResolution":true}`, 1)}, true, false},
		"sem conjuntos":        {map[string]string{"POST /graphql": none}, false, false},
		"proteção não se sabe": {map[string]string{"GET /rules/branches/main": `[]`}, true, true},
	} {
		client, url, _ := reviewServer(t, c.replies)
		if got, err := client.ThreadsBlockMerge(context.Background(), url, "t", "dono/api", "main"); got != c.want || (err != nil) != c.fails {
			t.Errorf("%s: %v %v", name, got, err)
		}
	}
}

func TestComentariosDoRevisorNoGitHub(t *testing.T) {
	ctx := context.Background()
	c, url, calls := reviewServer(t, map[string]string{
		"POST /issues/7/comments": `{"id":5}`, "PATCH /issues/comments/5": `{"id":5}`, "POST /pulls/7/comments": `{"id":9}`, "PATCH /pulls/comments/9": `{"id":9}`,
	})
	for _, id := range []string{"", "5"} {
		if got, err := c.PutChangeNote(ctx, url, "t", "dono/api", 7, id, "oi"); err != nil || got != "5" {
			t.Errorf("%q %v", got, err)
		}
	}
	change := scm.Change{IID: 7, Head: "h"}
	lc, err := c.PutLineComment(ctx, url, "t", "dono/api", change, scm.LineComment{Path: "a.go", Line: 3, Text: "x"})
	if err != nil || lc.ID != "9" {
		t.Fatalf("%+v %v", lc, err)
	}
	if sent := (*calls)[len(*calls)-1]; !strings.Contains(sent, `"commit_id":"h"`) || !strings.Contains(sent, `"side":"RIGHT"`) {
		t.Error(sent)
	}
	lc.Settled = true
	if _, err := c.PutLineComment(ctx, url, "t", "dono/api", change, lc); err != nil {
		t.Error(err)
	}
	change.IID = 8
	if _, err := c.PutLineComment(ctx, url, "t", "dono/api", change, scm.LineComment{}); scm.StatusOf(err) != 404 {
		t.Errorf("recusa: %v", err)
	}
	for _, call := range *calls {
		if strings.Contains(call, "/reviews") {
			t.Errorf("a API que aprova não é usada: %s", call)
		}
	}
}

func TestQuemAdministraNoGitHub(t *testing.T) {
	c, url, _ := reviewServer(t, map[string]string{
		"GET /collaborators/adm/permission":   `{"permission":"admin","role_name":"admin"}`,
		"GET /collaborators/man/permission":   `{"permission":"write","role_name":"maintain"}`,
		"GET /collaborators/write/permission": `{"permission":"write","role_name":"write"}`,
	})
	for user, want := range map[string]bool{"adm": true, "man": true, "write": false, "ninguem": false} {
		if got, err := c.Maintains(context.Background(), url, "t", "dono/api", user); err != nil || got != want {
			t.Errorf("%s: %v %v", user, got, err)
		}
	}
}

func TestRevisorRecusaProjetoInvalido(t *testing.T) {
	c, ctx := New(), context.Background()
	_, e1 := c.GetChange(ctx, "", "", "dono", 1)
	_, e2 := c.ChangeFiles(ctx, "", "", "dono", 1, 1)
	_, e3 := c.ThreadsBlockMerge(ctx, "", "", "dono", "main")
	_, e4 := c.PutChangeNote(ctx, "", "", "dono", 1, "", "")
	_, e5 := c.PutLineComment(ctx, "", "", "dono", scm.Change{}, scm.LineComment{})
	_, e6 := c.Maintains(ctx, "", "", "dono", "ana")
	for i, err := range []error{e1, e2, e3, e4, e5, e6} {
		if err == nil {
			t.Errorf("chamada %d deveria falhar", i+1)
		}
	}
}

// O que não vale mais tem a conversa resolvida, se a conta puder. Se não, o motivo volta.
func TestResolverConversaNoGitHub(t *testing.T) {
	const page = `{"data":{"repository":{"pullRequest":{"reviewThreads":{"pageInfo":{"hasNextPage":%t,"endCursor":"c"},"nodes":[{"id":"%s","isResolved":%t,"comments":{"nodes":[{"url":"https://github.com/dono/api/pull/7#discussion_r%s"}]}}]}}}}}`
	done := `{"data":{"resolveReviewThread":{"thread":{"id":"T"}}}}`
	for name, c := range map[string]struct {
		replies  []string
		resolves bool
		fails    bool
		open     string
	}{
		"na segunda página":   {[]string{fmt.Sprintf(page, true, "X", false, "99"), fmt.Sprintf(page, false, "T", false, "9"), done}, true, false, ""},
		"já resolvida":        {[]string{fmt.Sprintf(page, false, "T", true, "9")}, false, false, ""},
		"não encontrada":      {[]string{fmt.Sprintf(page, false, "X", false, "99")}, false, false, "não foi encontrada"},
		"sem permissão":       {[]string{fmt.Sprintf(page, false, "T", false, "9"), `{"errors":[{"type":"FORBIDDEN","message":"não pode"}]}`}, true, false, "não pode"},
		"servidor antigo":     {[]string{`{"errors":[{"type":"X","message":"campo desconhecido"}]}`}, false, false, "campo desconhecido"},
		"limite de uso":       {[]string{`{"errors":[{"type":"RATE_LIMITED","message":"rate limit"}]}`}, false, true, ""},
		"servidor fora do ar": {[]string{"500"}, false, true, ""},
	} {
		sent := []string{}
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			body, _ := io.ReadAll(r.Body)
			if r.Method == http.MethodPatch {
				_, _ = w.Write([]byte(`{"id":9}`))
				return
			}
			sent = append(sent, string(body))
			reply := c.replies[len(sent)-1]
			if reply == "500" {
				w.WriteHeader(http.StatusInternalServerError)
			}
			_, _ = w.Write([]byte(reply))
		}))
		lc, err := NewWithHTTP(ts.Client()).PutLineComment(context.Background(), ts.URL, "t", "dono/api", scm.Change{IID: 7}, scm.LineComment{ID: "9", Settled: true})
		ts.Close()
		if (err != nil) != c.fails || len(sent) != len(c.replies) || strings.Contains(sent[len(sent)-1], `"id":"T"`) != c.resolves {
			t.Errorf("%s: %v %q", name, err, sent)
		}
		if why := lc.Unresolved; (why != nil) != (c.open != "") || why != nil && !strings.Contains(why.Error(), c.open) {
			t.Errorf("%s: motivo de continuar aberta: %v", name, why)
		}
	}
}

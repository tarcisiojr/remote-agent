package gitlab

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"remote-agents/internal/controlplane/scm"
)

// reviewServer responde por "MÉTODO caminho" e guarda o que recebeu.
func reviewServer(t *testing.T, replies map[string]string) (*Client, string, *[]string) {
	t.Helper()
	calls := []string{}
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		key := r.Method + " " + strings.TrimPrefix(r.URL.Path, "/api/v4/projects/g/p")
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

func TestLerOMR(t *testing.T) {
	ctx := context.Background()
	const mr = `{"iid":7,"title":"T","state":"opened","draft":true,"sha":"h","source_branch":"x","target_branch":"main","source_project_id":2,"target_project_id":1,"author":{"username":"caio"},"diff_refs":`
	c, url, _ := reviewServer(t, map[string]string{
		"GET /merge_requests/7":       mr + `{"base_sha":"b","start_sha":"s","head_sha":"h"}}`,
		"GET /merge_requests/8":       mr + `null}`,
		"GET /merge_requests/7/diffs": `[{"new_path":"a.go","old_path":"b.go","diff":"@@ -0,0 +1 @@\n+x"},{"new_path":"g","collapsed":true}]`,
	})
	got, err := c.GetChange(ctx, url, "t", "g/p", 7)
	if waiting, err := c.GetChange(ctx, url, "t", "g/p", 8); !errors.Is(err, scm.ErrChangeNotReady) || !waiting.Open {
		t.Errorf("sem o diff: %+v %v", waiting, err)
	}
	if err != nil || !got.Open || !got.Draft || !got.Fork || got.Head != "h" || got.Base != "b" || got.Start != "s" || got.Ref != "refs/merge-requests/7/head" || got.Author != "caio" {
		t.Errorf("%+v %v", got, err)
	}
	if _, err := c.GetChange(ctx, url, "t", "g/p", 8); err == nil || scm.StatusOf(err) != 0 {
		t.Errorf("diff ainda não calculado: %v", err)
	}
	if _, err := c.GetChange(ctx, url, "t", "g/p", 9); scm.StatusOf(err) != 404 {
		t.Errorf("sem o MR: %v", err)
	}
	files, err := c.ChangeFiles(ctx, url, "t", "g/p", 7, 1000)
	if err != nil || len(files) != 2 || files[0].OldPath != "b.go" || files[0].Omitted || !files[1].Omitted {
		t.Errorf("%+v %v", files, err)
	}
	if _, err := c.ChangeFiles(ctx, url, "t", "g/p", 7, 5); !errors.Is(err, scm.ErrChangeTooLarge) {
		t.Errorf("limite: %v", err)
	}
	if _, err := c.ChangeFiles(ctx, url, "t", "g/p", 8, 5); err == nil {
		t.Error("sem o diff")
	}
}

func TestConversasQueTravamNoGitLab(t *testing.T) {
	for body, want := range map[string]bool{
		`{"only_allow_merge_if_all_discussions_are_resolved":false}`: false,
		`{"only_allow_merge_if_all_discussions_are_resolved":true}`:  true,
		`{}`: true,
	} {
		c, url, _ := reviewServer(t, map[string]string{"GET ": body})
		if got, err := c.ThreadsBlockMerge(context.Background(), url, "t", "g/p", "main"); err != nil || got != want {
			t.Errorf("%s: %v %v", body, got, err)
		}
	}
	c, url, _ := reviewServer(t, nil)
	if got, err := c.ThreadsBlockMerge(context.Background(), url, "t", "g/p", "main"); err == nil || !got {
		t.Errorf("na dúvida, travam: %v %v", got, err)
	}
}

// A recusa de resolver não é uma falha; uma queda, sim, ou a conversa ficaria aberta.
func TestResolverConversaNoGitLab(t *testing.T) {
	for status, fails := range map[int]bool{403: false, 404: false, 429: true, 502: true} {
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !strings.Contains(r.URL.Path, "/notes/") {
				w.WriteHeader(status)
			}
			_, _ = w.Write([]byte(`{}`))
		}))
		_, err := NewWithHTTP(ts.Client()).PutLineComment(context.Background(), ts.URL, "t", "g/p", scm.Change{IID: 7}, scm.LineComment{ID: "9", Thread: "abc", Settled: true})
		ts.Close()
		if (err != nil) != fails {
			t.Errorf("%d: %v", status, err)
		}
	}
}

func TestComentariosDoRevisorNoGitLab(t *testing.T) {
	ctx := context.Background()
	c, url, calls := reviewServer(t, map[string]string{
		"POST /merge_requests/7/notes":                  `{"id":5}`,
		"PUT /merge_requests/7/notes/5":                 `{"id":5}`,
		"POST /merge_requests/7/discussions":            `{"id":"abc","notes":[{"id":9}]}`,
		"POST /merge_requests/8/discussions":            `{"id":"abc"}`,
		"PUT /merge_requests/7/discussions/abc/notes/9": `{}`,
	})
	if id, err := c.PutChangeNote(ctx, url, "t", "g/p", 7, "", "oi\n/approve"); err != nil || id != "5" {
		t.Errorf("%q %v", id, err)
	}
	if id, err := c.PutChangeNote(ctx, url, "t", "g/p", 7, "5", "oi"); err != nil || id != "5" {
		t.Errorf("%q %v", id, err)
	}
	change := scm.Change{IID: 7, Head: "h", Base: "b", Start: "s"}
	lc, err := c.PutLineComment(ctx, url, "t", "g/p", change, scm.LineComment{Path: "a.go", Line: 3, Text: "x\n/merge"})
	if err != nil || lc.ID != "9" || lc.Thread != "abc" {
		t.Fatalf("%+v %v", lc, err)
	}
	var sent struct {
		Body     string
		Position map[string]any
	}
	last := (*calls)[len(*calls)-1]
	_ = json.Unmarshal([]byte(last[strings.Index(last, "{"):]), &sent)
	if p := sent.Position; p["new_line"] != 3.0 || p["old_path"] != "a.go" || p["head_sha"] != "h" || p["start_sha"] != "s" || p["old_line"] != nil || sent.Body != "x\n\\/merge" {
		t.Errorf("%+v", sent)
	}
	lc.Settled = true // a conversa não existe mais no simulado: a recusa de resolver não é falha
	if got, err := c.PutLineComment(ctx, url, "t", "g/p", change, lc); err != nil || scm.StatusOf(got.Unresolved) != 404 || !strings.Contains((*calls)[len(*calls)-1], `discussions/abc {"resolved":true}`) {
		t.Errorf("%v %q", err, *calls)
	}
	lc.ID = "10"
	if _, err := c.PutLineComment(ctx, url, "t", "g/p", change, lc); scm.StatusOf(err) != 404 {
		t.Errorf("comentário apagado: %v", err)
	}
	for _, iid := range []int{8, 9} {
		change.IID = iid
		if _, err := c.PutLineComment(ctx, url, "t", "g/p", change, scm.LineComment{Path: "a.go", Line: 3}); err == nil {
			t.Errorf("MR %d deveria falhar", iid)
		}
	}
}

func TestQuemAdministraNoGitLab(t *testing.T) {
	c, url, _ := reviewServer(t, map[string]string{"GET /members/all": `[{"username":"ana2","access_level":50,"state":"active"},{"username":"Ana","access_level":40,"state":"active"},
		{"username":"dev","access_level":30,"state":"active"},{"username":"saiu","access_level":50,"state":"blocked"}]`})
	for user, want := range map[string]bool{"ana": true, "dev": false, "saiu": false, "ninguem": false} {
		if got, err := c.Maintains(context.Background(), url, "t", "g/p", user); err != nil || got != want {
			t.Errorf("%s: %v %v", user, got, err)
		}
	}
	c, url, _ = reviewServer(t, nil)
	if got, err := c.Maintains(context.Background(), url, "t", "g/p", "ana"); err == nil || got {
		t.Error("sem resposta, ninguém administra")
	}
}

func TestEventosDoMR(t *testing.T) {
	for name, c := range map[string]struct {
		attrs, changes string
		want           *scm.ChangeEvent
	}{
		"aberto":           {`"action":"open"`, `{}`, &scm.ChangeEvent{Kind: scm.ChangeOpened}},
		"reaberto":         {`"action":"reopen","draft":true`, `{}`, &scm.ChangeEvent{Kind: scm.ChangeOpened, Draft: true}},
		"saiu do rascunho": {`"action":"update"`, `{"draft":{"previous":true,"current":false}}`, &scm.ChangeEvent{Kind: scm.ChangeReady}},
		"push":             {`"action":"update","oldrev":"c0"`, `{}`, &scm.ChangeEvent{Kind: scm.ChangePushed}},
		"virou rascunho":   {`"action":"update","draft":true`, `{"draft":{"previous":false,"current":true}}`, nil},
		"título":           {`"action":"update"`, `{}`, nil},
		"de um fork":       {`"action":"open","source_project_id":2`, `{}`, &scm.ChangeEvent{Kind: scm.ChangeOpened, Fork: true}},
	} {
		body := `{"object_kind":"merge_request","project":{"path_with_namespace":"g/p"},"changes":` + c.changes + `,"object_attributes":{"iid":7,"source_project_id":1,"target_project_id":1,"last_commit":{"id":"h"},` + c.attrs + `}}`
		ev, err := parseHook(nil, []byte(body))
		got, _ := ev.(*scm.ChangeEvent)
		if c.want != nil {
			c.want.Project, c.want.IID, c.want.Head = "g/p", 7, "h"
		}
		if err != nil || (got == nil) != (c.want == nil) || got != nil && *got != *c.want {
			t.Errorf("%s: %+v %v", name, ev, err)
		}
	}
}

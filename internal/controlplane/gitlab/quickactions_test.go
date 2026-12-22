package gitlab

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"remote-agents/internal/controlplane/scm"
)

func TestPlainText(t *testing.T) {
	for text, want := range map[string]string{
		"/ready":                    `\/ready`,
		"Pronto.\n/Merge agora\nok": "Pronto.\n\\/Merge agora\nok",
		"a\n/ready\n/approve":       "a\n\\/ready\n\\/approve",
		"a\r\n/ready\r\nb":          "a\n\\/ready\nb",
		"a\n\r/me\rrge":             "a\n\\/merge",
		"  /create_merge_request x": `  \/create_merge_request x`,
		"/ready  \nfim":             "\\/ready  \nfim",
		"/etc/hosts mudou":          "/etc/hosts mudou",
		"veja /ready no texto":      "veja /ready no texto",
		`\/ready`:                   `\/ready`,
		"":                          "",
	} {
		if got := plainText(text); got != want {
			t.Errorf("plainText(%q) = %q, esperado %q", text, got, want)
		}
	}
}

func TestTextoPublicadoNaoExecutaAcoes(t *testing.T) {
	var sent []string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct{ Body, Description string }
		_ = json.NewDecoder(r.Body).Decode(&body)
		sent = append(sent, body.Body+body.Description)
		_, _ = w.Write([]byte(`{}`))
	}))
	defer ts.Close()
	c, ctx, text := NewWithHTTP(ts.Client()), context.Background(), "Feito.\n/ready"
	if _, err := c.CreateMergeRequest(ctx, ts.URL, "t", "g/p", scm.MergeRequest{Description: text, ByAgent: true}); err != nil {
		t.Fatal(err)
	}
	if err := c.CommentMergeRequest(ctx, ts.URL, "t", "g/p", 1, text); err != nil {
		t.Fatal(err)
	}
	if err := c.CommentIssue(ctx, ts.URL, "t", "g/p", 1, text); err != nil {
		t.Fatal(err)
	}
	if len(sent) != 3 {
		t.Fatalf("pedidos: %q", sent)
	}
	for _, got := range sent {
		if !strings.Contains(got, "\n\\/ready") {
			t.Errorf("a ação seria executada: %q", got)
		}
	}
	// O texto que a pessoa escreve ao abrir o MR sai como está.
	if _, err := c.CreateMergeRequest(ctx, ts.URL, "t", "g/p", scm.MergeRequest{Description: text}); err != nil || sent[3] != text {
		t.Errorf("da pessoa: %q %v", sent, err)
	}
}

func TestBranchPadrao(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.EscapedPath() {
		case "/api/v4/projects/g%2Fsub%2Fp":
			_, _ = w.Write([]byte(`{"default_branch":"feature/x"}`))
		case "/api/v4/projects/g%2Fvazio":
			_, _ = w.Write([]byte(`{"default_branch":null,"empty_repo":true}`))
		case "/api/v4/projects/g%2Fsem-acesso":
			_, _ = w.Write([]byte(`{"id":1}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer ts.Close()
	c := NewWithHTTP(ts.Client())
	for project, want := range map[string]string{"g/sub/p": "feature/x", "g/vazio": ""} {
		if got, err := c.DefaultBranch(context.Background(), ts.URL, "t", project); err != nil || got != want {
			t.Errorf("%s: %q %v", project, got, err)
		}
	}
	for _, project := range []string{"g/sem-acesso", "g/nenhum"} {
		if got, err := c.DefaultBranch(context.Background(), ts.URL, "t", project); err == nil {
			t.Errorf("%s: %q sem erro", project, got)
		}
	}
}

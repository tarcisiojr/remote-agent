package scm

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func caller() *Caller { return NewCaller("SCM", nil, func(b []byte) string { return string(b) }) }

func TestDo(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ok":
			_, _ = w.Write([]byte(`{"eco":"` + r.Header.Get("X-Token") + `"}`))
		case "/vazio":
			w.WriteHeader(http.StatusNoContent)
		case "/401":
			w.WriteHeader(http.StatusUnauthorized)
		case "/403":
			w.WriteHeader(http.StatusForbidden)
		default:
			w.WriteHeader(http.StatusTeapot)
			_, _ = w.Write([]byte("motivo" + strings.Repeat("x", maxErrorBody)))
		}
	}))
	defer ts.Close()
	ctx, c := context.Background(), caller()
	header := http.Header{"X-Token": {"abc"}}

	var out struct{ Eco string }
	if err := c.Do(ctx, http.MethodPost, ts.URL+"/ok", header, map[string]string{"a": "b"}, &out); err != nil || out.Eco != "abc" {
		t.Fatalf("Do = %+v, %v", out, err)
	}
	if err := c.Do(ctx, http.MethodDelete, ts.URL+"/vazio", header, nil, nil); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/401", "/403"} {
		if err := c.Do(ctx, http.MethodGet, ts.URL+path, header, nil, nil); !errors.Is(err, ErrUnauthorized) {
			t.Errorf("%s: %v", path, err)
		}
	}
	err := c.Do(ctx, http.MethodGet, ts.URL+"/erro", header, nil, nil)
	if err == nil || !strings.Contains(err.Error(), "SCM respondeu 418: motivo") || len(err.Error()) > maxErrorBody+100 {
		t.Errorf("resposta de erro: %.80v", err)
	}
	if err := c.Do(ctx, http.MethodGet, "http://127.0.0.1:1", header, nil, nil); err == nil || !strings.Contains(err.Error(), "SCM indisponível") {
		t.Errorf("fora do ar: %v", err)
	}
	if err := c.Do(ctx, http.MethodGet, "::", header, nil, nil); err == nil {
		t.Error("endereço inválido deveria falhar")
	}
	if err := c.Do(ctx, http.MethodGet, ts.URL, header, func() {}, nil); err == nil {
		t.Error("corpo que não vira JSON deveria falhar")
	}
}

func TestRedirecionamentoNaoLevaOToken(t *testing.T) {
	leaked := false
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { leaked = true }))
	defer other.Close()
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/fora":
			http.Redirect(w, r, other.URL, http.StatusTemporaryRedirect)
		case "/dentro":
			http.Redirect(w, r, "/destino", http.StatusTemporaryRedirect)
		case "/laco":
			http.Redirect(w, r, "/laco", http.StatusTemporaryRedirect)
		}
	}))
	defer ts.Close()
	ctx, c := context.Background(), caller()
	header := http.Header{"Private-Token": {"segredo"}}
	if err := c.Do(ctx, http.MethodGet, ts.URL+"/fora", header, nil, nil); err == nil || leaked {
		t.Fatalf("o token foi a outro host: %v", err)
	}
	if err := c.Do(ctx, http.MethodGet, ts.URL+"/dentro", header, nil, nil); err != nil {
		t.Fatalf("no mesmo host pode: %v", err)
	}
	if err := c.Do(ctx, http.MethodGet, ts.URL+"/laco", header, nil, nil); err == nil || !strings.Contains(err.Error(), "demais") {
		t.Fatalf("laço: %v", err)
	}
}

func TestValidBaseURL(t *testing.T) {
	for raw, want := range map[string]bool{
		"https://github.com": true, "https://git.empresa.com:8443/": true, "http://127.0.0.1:9000": true,
		"http://github.com": false, "http://127.0.0.1.evil.com": false, "ftp://x": false, "https://": false, "::": false, "": false,
		"https://a:b@github.com": false, "https://github.com/api": false, "https://github.com?x=1": false, "https://github.com#x": false,
	} {
		if got := ValidBaseURL(raw); got != want {
			t.Errorf("ValidBaseURL(%q) = %v", raw, got)
		}
	}
}

func TestSameHost(t *testing.T) {
	for _, c := range []struct {
		repo, base string
		want       bool
	}{
		{"https://github.com/a/b", "https://github.com", true},
		{"https://GitHub.com:443/a/b", "https://github.com", true},
		{"https://git.x.com:8443/a/b", "https://git.x.com:8443", true},
		{"https://git.x.com/a/b", "https://git.x.com:8443", false},
		{"https://github.com.evil.com/a/b", "https://github.com", false},
		{"https://github.com@evil.com/a/b", "https://github.com", false},
		{"https://sub.github.com/a/b", "https://github.com", false},
		{"", "", false},
		{"::", "https://github.com", false},
	} {
		if got := SameHost(c.repo, c.base); got != c.want {
			t.Errorf("SameHost(%q, %q) = %v", c.repo, c.base, got)
		}
	}
}

func TestProjectPath(t *testing.T) {
	if got, err := ProjectPath("https://github.com/a/b.git", "https://github.com"); err != nil || got != "a/b" {
		t.Fatalf("ProjectPath = %q, %v", got, err)
	}
	for _, bad := range []string{"", "::", "https://gitlab.com/a/b", "https://github.com/a"} {
		if _, err := ProjectPath(bad, "https://github.com"); err == nil {
			t.Errorf("%q deveria falhar", bad)
		}
	}
}

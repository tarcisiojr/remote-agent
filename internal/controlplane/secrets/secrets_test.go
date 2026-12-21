package secrets

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/scm"
)

// fakeBao imita o KV v2 do OpenBao.
type fakeBao struct {
	mu    sync.Mutex
	data  map[string]map[string]string
	token string
}

func (f *fakeBao) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if r.Header.Get("X-Vault-Token") != f.token {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	path := strings.TrimPrefix(strings.TrimPrefix(r.URL.Path, "/v1/secret/data/"), "/v1/secret/metadata/")
	switch r.Method {
	case http.MethodGet:
		d, ok := f.data[path]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"data": d}})
	case http.MethodPost:
		var body struct {
			Data map[string]string `json:"data"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		f.data[path] = body.Data
		_, _ = w.Write([]byte(`{"data":{}}`))
	case http.MethodDelete:
		delete(f.data, path)
		w.WriteHeader(http.StatusNoContent)
	}
}

func stores(t *testing.T) map[string]KV {
	t.Helper()
	fake := &fakeBao{data: map[string]map[string]string{}, token: "tok"}
	ts := httptest.NewServer(fake)
	t.Cleanup(ts.Close)
	return map[string]KV{"vault": NewVault(ts.URL+"/", "tok"), "memoria": NewMemory()}
}

func TestStoreDeSegredos(t *testing.T) {
	for name, kv := range stores(t) {
		t.Run(name, func(t *testing.T) {
			s := NewStore(kv)
			ctx := context.Background()
			if names, err := s.EnvNames(ctx, "u1"); err != nil || len(names) != 0 {
				t.Fatalf("vazio: %v %v", names, err)
			}
			if err := s.SetEnv(ctx, "u1", "NPM_TOKEN", "abc"); err != nil {
				t.Fatal(err)
			}
			_ = s.SetEnv(ctx, "u1", "API_KEY", "x")
			names, _ := s.EnvNames(ctx, "u1")
			if strings.Join(names, ",") != "API_KEY,NPM_TOKEN" {
				t.Fatalf("nomes: %v", names)
			}
			env, _ := s.Env(ctx, "u1")
			if env["NPM_TOKEN"] != "abc" {
				t.Fatalf("env: %v", env)
			}
			for _, bad := range []string{"minusculo", "AGENTD_TOKEN", "HTTPS_PROXY", "GITLAB_TOKEN"} {
				if err := s.SetEnv(ctx, "u1", bad, "x"); !errors.Is(err, ErrInvalid) {
					t.Errorf("%s deveria ser recusado: %v", bad, err)
				}
			}
			if err := s.SetEnv(ctx, "u1", "GRANDE", strings.Repeat("x", MaxValueSize+1)); !errors.Is(err, ErrInvalid) {
				t.Fatalf("valor grande: %v", err)
			}
			if err := s.DeleteEnv(ctx, "u1", "API_KEY"); err != nil {
				t.Fatal(err)
			}
			if err := s.DeleteEnv(ctx, "u1", "API_KEY"); !errors.Is(err, cp.ErrNotFound) {
				t.Fatalf("apagar de novo: %v", err)
			}

			if _, _, ok, _ := s.Account(ctx, cp.ProviderGitLab, "u1"); ok {
				t.Fatal("sem credencial ainda")
			}
			if err := s.SetCredential(ctx, scm.GitLab, "u1", cp.GitCredential{BaseURL: "https://gitlab.com", Token: "glpat"}, "ana"); err != nil {
				t.Fatal(err)
			}
			cred, user, ok, err := s.Account(ctx, cp.ProviderGitLab, "u1")
			if err != nil || !ok || user != "ana" || cred.Token != "glpat" || cred.BaseURL != "https://gitlab.com" {
				t.Fatalf("Account = %+v %q %v %v", cred, user, ok, err)
			}
			// As duas contas convivem: apagar uma não mexe na outra.
			if _, _, ok, _ := s.Account(ctx, cp.ProviderGitHub, "u1"); ok {
				t.Fatal("conectar o GitLab não conecta o GitHub")
			}
			if err := s.SetCredential(ctx, scm.GitHub, "u1", cp.GitCredential{BaseURL: "https://github.com", Token: "ghp"}, "ana-gh"); err != nil {
				t.Fatal(err)
			}
			if err := s.DeleteCredential(ctx, scm.GitLab, "u1"); err != nil {
				t.Fatal(err)
			}
			if _, _, ok, _ := s.Account(ctx, cp.ProviderGitLab, "u1"); ok {
				t.Fatal("credencial deveria ter sido apagada")
			}
			if cred, _, ok, err := s.Account(ctx, cp.ProviderGitHub, "u1"); err != nil || !ok || cred.Token != "ghp" {
				t.Fatalf("GitHub = %+v %v %v", cred, ok, err)
			}

			if hook, err := s.ChatWebhook(ctx, "u1"); err != nil || hook != "" {
				t.Fatalf("sem avisos ainda: %q %v", hook, err)
			}
			if err := s.SetChatWebhook(ctx, "u1", "https://chat.googleapis.com/v1/spaces/X/messages?key=k&token=t"); err != nil {
				t.Fatal(err)
			}
			if hook, _ := s.ChatWebhook(ctx, "u1"); !strings.Contains(hook, "spaces/X") {
				t.Fatalf("webhook: %q", hook)
			}
			if err := s.DeleteChatWebhook(ctx, "u1"); err != nil {
				t.Fatal(err)
			}
			if hook, _ := s.ChatWebhook(ctx, "u1"); hook != "" {
				t.Fatalf("apagado: %q", hook)
			}
		})
	}
}

func TestVaultComErros(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer ts.Close()
	v := NewVault(ts.URL, "tok")
	ctx := context.Background()
	if _, err := v.Read(ctx, "x"); err == nil {
		t.Fatal("erro 500 deveria falhar")
	}
	s := NewStore(v)
	if err := s.SetEnv(ctx, "u1", "A_B", "x"); err == nil {
		t.Fatal("SetEnv deveria propagar o erro do cofre")
	}
	if err := s.DeleteEnv(ctx, "u1", "A_B"); err == nil {
		t.Fatal("DeleteEnv deveria propagar o erro do cofre")
	}
	if _, err := s.EnvNames(ctx, "u1"); err == nil {
		t.Fatal("EnvNames deveria propagar o erro do cofre")
	}
	down := NewVault("http://127.0.0.1:1", "tok")
	if err := down.Write(ctx, "x", map[string]string{}); err == nil {
		t.Fatal("cofre fora do ar deveria falhar")
	}
}

func TestRenovacaoDoTokenContinuaDepoisDeFalhar(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	calls := 0
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/auth/token/renew-self" || r.Header.Get("X-Vault-Token") != "tok" {
			t.Errorf("requisição inesperada: %s %s", r.Method, r.URL.Path)
		}
		calls++
		switch calls {
		case 1:
			w.WriteHeader(http.StatusServiceUnavailable)
		case 3:
			cancel()
		}
	}))
	defer ts.Close()
	var failures []error
	NewVault(ts.URL, "tok").KeepRenewed(ctx, time.Millisecond, func(err error) { failures = append(failures, err) })
	if calls < 3 || len(failures) != 1 || !strings.Contains(failures[0].Error(), "503") {
		t.Fatalf("chamadas = %d, falhas = %v", calls, failures)
	}
}

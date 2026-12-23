package secrets

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	cp "remote-agents/internal/controlplane"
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
			_, _ = w.Write([]byte(`{"errors":[]}`))
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"data": d}})
	case http.MethodPost:
		var body struct {
			Data    map[string]string `json:"data"`
			Options map[string]int    `json:"options"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		if _, first := body.Options["cas"]; first && f.data[path] != nil {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"errors":["check-and-set parameter did not match the current version"]}`))
			return
		}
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

func TestChaveDeAssinatura(t *testing.T) {
	for name, kv := range stores(t) {
		t.Run(name, func(t *testing.T) {
			s, ctx := NewStore(kv), t.Context()
			if key, err := s.SigningKey(ctx); err != nil || key != (cp.SigningKey{}) {
				t.Fatalf("vazia: %+v %v", key, err)
			}
			for i, want := range []bool{true, false} { // a segunda partida não troca a chave
				if created, err := s.CreateSigningKey(ctx, cp.SigningKey{Current: string(rune('a' + i))}); err != nil || created != want {
					t.Fatalf("criação %d: %v %v", i, created, err)
				}
			}
			if key, err := s.SigningKey(ctx); err != nil || key != (cp.SigningKey{Current: "a"}) {
				t.Fatalf("criada: %+v %v", key, err)
			}
			next := cp.SigningKey{Current: "b", Previous: "a", PreviousUntil: time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC), Adopted: true}
			if err := s.SetSigningKey(ctx, next); err != nil {
				t.Fatal(err)
			}
			if key, err := s.SigningKey(ctx); err != nil || key != next {
				t.Fatalf("trocada: %+v %v", key, err)
			}
		})
	}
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

			work := cp.Connection{ID: "con-1", OwnerID: "u1", Provider: cp.ProviderGitLab, BaseURL: "https://gitlab.com", Username: "ana"}
			personal := work
			personal.ID = "con-2"
			token := func(c cp.Connection) string {
				t.Helper()
				token, err := s.ConnectionToken(ctx, c)
				if err != nil {
					t.Fatal(err)
				}
				return token
			}
			if token(work) != "" {
				t.Fatal("sem token ainda")
			}
			if err := errors.Join(s.SetConnectionToken(ctx, work, "glpat"), s.SetConnectionToken(ctx, personal, "outro")); err != nil {
				t.Fatal(err)
			}
			if token(work) != "glpat" || token(personal) != "outro" {
				t.Fatal("cada conta tem o próprio token")
			}
			// Um token gravado para outro servidor ou usuário não vale.
			elsewhere, someone := work, work
			elsewhere.BaseURL, someone.Username = "https://evil.example.com", "bia"
			if token(elsewhere) != "" || token(someone) != "" {
				t.Fatal("o token saiu com a identidade errada")
			}
			if err := s.DeleteConnectionToken(ctx, "con-1"); err != nil {
				t.Fatal(err)
			}
			if token(work) != "" || token(personal) != "outro" {
				t.Fatal("apagar um token não mexe no outro")
			}

			// A autorização tem o mesmo cuidado, e é de uma aplicação só.
			byApp := personal
			byApp.Auth, byApp.AppID = cp.AuthOAuth, "app-1"
			at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
			given := cp.CodeGrant{AppID: "app-1", Access: "acesso", Refresh: "renovacao", RenewAt: at, ExpiresAt: at.Add(time.Hour)}
			if got, err := s.ConnectionGrant(ctx, byApp); err != nil || got != (cp.CodeGrant{}) {
				t.Fatalf("o token pessoal não é uma autorização: %+v %v", got, err)
			}
			if err := s.SetConnectionGrant(ctx, byApp, given); err != nil {
				t.Fatal(err)
			}
			if got, err := s.ConnectionGrant(ctx, byApp); err != nil || got != given {
				t.Fatalf("autorização: %+v %v", got, err)
			}
			if token(personal) != "" {
				t.Fatal("a autorização saiu como token pessoal")
			}
			elsewhere, someone, otherApp := byApp, byApp, byApp
			elsewhere.BaseURL, someone.Username, otherApp.AppID = "https://evil.example.com", "bia", "app-2"
			for _, c := range []cp.Connection{elsewhere, someone, otherApp} {
				if got, err := s.ConnectionGrant(ctx, c); err != nil || got != (cp.CodeGrant{}) {
					t.Fatalf("a autorização saiu com a identidade errada: %+v %v", got, err)
				}
			}
			if err := s.SetCodeAppSecret(ctx, "app-1", "segredo"); err != nil {
				t.Fatal(err)
			}
			if secret, err := s.CodeAppSecret(ctx, "app-1"); err != nil || secret != "segredo" {
				t.Fatalf("segredo da aplicação: %q %v", secret, err)
			}
			if err := s.DeleteCodeAppSecret(ctx, "app-1"); err != nil {
				t.Fatal(err)
			}
			if secret, err := s.CodeAppSecret(ctx, "app-1"); err != nil || secret != "" {
				t.Fatalf("segredo apagado: %q %v", secret, err)
			}

			// O formato antigo, de uma conta por servidor.
			if err := kv.Write(ctx, "users/u1/gitlab", map[string]string{"token": "antigo", "baseUrl": "https://gitlab.com", "username": "ana"}); err != nil {
				t.Fatal(err)
			}
			old, err := s.LegacyAccount(ctx, "u1", cp.ProviderGitLab)
			if err != nil || old.Token != "antigo" || old.Username != "ana" || old.BaseURL != "https://gitlab.com" || old.OwnerID != "u1" || old.Provider != cp.ProviderGitLab {
				t.Fatalf("conta antiga = %+v %v", old, err)
			}
			if err := s.DeleteLegacyAccount(ctx, "u1", cp.ProviderGitLab); err != nil {
				t.Fatal(err)
			}
			if old, err := s.LegacyAccount(ctx, "u1", cp.ProviderGitLab); err != nil || old.Token != "" {
				t.Fatalf("a conta antiga deveria ter saído: %+v %v", old, err)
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

// Só o 404 que o cofre dá a um caminho vazio quer dizer "não existe". O do motor
// KV fora do lugar, ou de outro programa no endereço, é uma falha: tratado como
// vazio, daria por perdidos segredos que existem.
func TestVaultDistingueOs404(t *testing.T) {
	var body string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(body))
	}))
	defer ts.Close()
	v, ctx := NewVault(ts.URL, "tok"), context.Background()
	for name, c := range map[string]struct {
		body  string
		empty bool
	}{
		"caminho vazio":     {`{"errors":[]}`, true},
		"versão apagada":    {`{"data":{"data":null,"metadata":{"version":2}}}`, true},
		"motor não montado": {`{"errors":["no handler for route \"secret/data/x\". route entry not found."]}`, false},
		"erros ilegíveis":   {`{"errors":"x"}`, false},
		"outro JSON":        {`{"message":"not found"}`, false},
		"página de um site": {`<html>404</html>`, false},
		"sem corpo":         {``, false},
	} {
		body = c.body
		if data, err := v.Read(ctx, "x"); (err == nil) != c.empty || len(data) != 0 {
			t.Errorf("%s: %v %v", name, data, err)
		}
		// Quem grava, apaga, renova ou pergunta a validade nunca recebe "não existe".
		if v.Write(ctx, "x", nil) == nil || v.Delete(ctx, "x") == nil || v.Renew(ctx) == nil {
			t.Errorf("%s: o pedido que não chegou foi dado por feito", name)
		}
		if _, _, err := v.TokenTTL(ctx); err == nil {
			t.Errorf("%s: validade sem resposta", name)
		}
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

func TestValorDeUmaVariavel(t *testing.T) {
	for name, kv := range stores(t) {
		t.Run(name, func(t *testing.T) {
			s, ctx := NewStore(kv), context.Background()
			v := cp.Variable{ID: "var-1", TeamID: "web", Repo: "gitlab.example.com/acme/api", Name: "TOKEN"}
			if _, ok, err := s.VariableValue(ctx, v); ok || err != nil {
				t.Fatalf("sem valor: %v %v", ok, err)
			}
			for _, value := range []string{"um", "dois"} {
				if err := s.SetVariableValue(ctx, v, value); err != nil {
					t.Fatal(err)
				}
				if got, ok, err := s.VariableValue(ctx, v); got != value || !ok || err != nil {
					t.Fatalf("%q %v %v", got, ok, err)
				}
			}
			for what, other := range map[string]func(*cp.Variable){
				"outro time": func(v *cp.Variable) { v.TeamID = "dados" }, "de uma pessoa": func(v *cp.Variable) { v.TeamID, v.OwnerID = "", "u1" },
				"outro repositório": func(v *cp.Variable) { v.Repo = "" }, "outro nome": func(v *cp.Variable) { v.Name = "OUTRO" },
			} {
				changed := v
				other(&changed)
				if got, ok, err := s.VariableValue(ctx, changed); got != "" || ok || err != nil {
					t.Errorf("%s: %q %v %v", what, got, ok, err)
				}
			}
			if err := s.DeleteVariableValue(ctx, v.ID); err != nil {
				t.Fatal(err)
			}
			if _, ok, _ := s.VariableValue(ctx, v); ok {
				t.Error("apagada")
			}
		})
	}
}

func TestLimiteDeVariaveisDaPessoa(t *testing.T) {
	s, ctx := NewStore(NewMemory()), context.Background()
	for i := range cp.MaxOwnVariables {
		if err := s.SetEnv(ctx, "u1", fmt.Sprintf("V%d", i), "x"); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.SetEnv(ctx, "u1", "MAIS", "x"); !errors.Is(err, ErrInvalid) {
		t.Errorf("no limite: %v", err)
	}
	if err := s.SetEnv(ctx, "u1", "V0", "y"); err != nil {
		t.Errorf("trocar uma no limite: %v", err)
	}
}

package github

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"remote-agents/internal/controlplane/scm"
)

func states(r scm.TokenReport) string {
	parts := []string{}
	for _, p := range r.Permissions {
		parts = append(parts, p.Key+"="+p.State)
	}
	return strings.Join(parts, " ")
}

func TestPermissoesDeTokenClassico(t *testing.T) {
	cases := []struct {
		scopes, want, detail string
	}{
		{"repo, workflow, project", "contents=granted merge_requests=granted issues=granted boards=granted workflows=granted actions=granted", "Escopo repo."},
		{"public_repo, read:project", "contents=granted merge_requests=granted issues=granted boards=missing workflows=missing actions=granted", "só repositórios públicos"},
		{"", "contents=missing merge_requests=missing issues=missing boards=missing workflows=missing actions=missing", "Inclua o escopo repo."},
	}
	for _, tc := range cases {
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("X-OAuth-Scopes", tc.scopes)
			_, _ = w.Write([]byte(`{"login":"ana"}`))
		}))
		r, err := NewWithHTTP(ts.Client()).Permissions(context.Background(), ts.URL, "ghp_x", []string{"dono/api"})
		ts.Close()
		if err != nil || r.Kind != "clássico" || states(r) != tc.want || !strings.Contains(r.Permissions[0].Detail, tc.detail) {
			t.Errorf("escopos %q: %s %+v %v", tc.scopes, states(r), r.Permissions[0], err)
		}
	}
}

func TestPermissoesDeTokenFineGrained(t *testing.T) {
	var probes []string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/actions/runs") {
			switch {
			case strings.Contains(r.URL.Path, "/api/actions") && !strings.Contains(r.URL.Path, "/quebrado/"):
				w.WriteHeader(http.StatusForbidden)
			case strings.Contains(r.URL.Path, "/quebrado/"):
				w.WriteHeader(http.StatusInternalServerError)
			default:
				_, _ = w.Write([]byte(`{"workflow_runs":[]}`))
			}
			return
		}
		if r.Method == http.MethodGet {
			// Um fine-grained também recebe o cabeçalho, vazio: vale o prefixo.
			w.Header().Set("X-OAuth-Scopes", "")
			_, _ = w.Write([]byte(`{"login":"ana"}`))
			return
		}
		probes = append(probes, r.URL.Path)
		switch {
		case strings.Contains(r.URL.Path, "/fora/"):
			w.WriteHeader(http.StatusNotFound)
		case strings.Contains(r.URL.Path, "/quebrado/"):
			w.WriteHeader(http.StatusInternalServerError)
		case strings.HasSuffix(r.URL.Path, "/issues"):
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"message":"Resource not accessible by personal access token"}`))
		default:
			w.WriteHeader(http.StatusUnprocessableEntity)
		}
	}))
	defer ts.Close()
	c, ctx := NewWithHTTP(ts.Client()), context.Background()

	r, err := c.Permissions(ctx, ts.URL, "github_pat_x", []string{"dono/api", "dono/web", "dono/a", "dono/b"})
	if err != nil || r.Kind != "fine-grained" || states(r) != "contents=granted merge_requests=granted issues=missing boards=unknown workflows=unknown actions=missing" {
		t.Fatalf("relatório: %s %v", states(r), err)
	}
	if len(probes) != 9 {
		t.Fatalf("deveria sondar só 3 repositórios, com 3 pedidos cada: %v", probes)
	}
	if d := r.Permissions[2].Detail; d != "Falta leitura e escrita em dono/api, dono/web, dono/a." {
		t.Fatalf("detalhe: %s", d)
	}
	if !strings.Contains(r.Permissions[3].Detail, "escopo project") {
		t.Fatalf("quadros: %s", r.Permissions[3].Detail)
	}

	r, _ = c.Permissions(ctx, ts.URL, "github_pat_x", []string{"fora/api"})
	if states(r) != "contents=missing merge_requests=missing issues=missing boards=unknown workflows=unknown actions=missing" {
		t.Fatalf("repositório fora do token: %s", states(r))
	}
	r, _ = c.Permissions(ctx, ts.URL, "github_pat_x", []string{"quebrado/api", "invalido"})
	if states(r) != "contents=unknown merge_requests=unknown issues=unknown boards=unknown workflows=unknown actions=unknown" ||
		!strings.Contains(r.Permissions[0].Detail, "quebrado/api, invalido") {
		t.Fatalf("sem resposta esperada: %s %s", states(r), r.Permissions[0].Detail)
	}
	r, _ = c.Permissions(ctx, ts.URL, "github_pat_x", []string{"dono/web"})
	if a := r.Permissions[5]; a.State != scm.PermissionGranted || a.Detail != "Leitura em dono/web." {
		t.Fatalf("leitura do CI: %+v", a)
	}
	r, _ = c.Permissions(ctx, ts.URL, "github_pat_x", nil)
	if r.Permissions[0].State != scm.PermissionUnknown || !strings.Contains(r.Permissions[0].Detail, "automações") {
		t.Fatalf("sem repositórios: %+v", r.Permissions[0])
	}
}

// O limite de uso é um 403 como o da permissão que falta, e não diz nada dela.
func TestLimiteDeUsoNaoEFaltaDePermissao(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v3/user" {
			_, _ = w.Write([]byte(`{"login":"ana"}`))
			return
		}
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"message":"You have exceeded a secondary rate limit"}`))
	}))
	defer ts.Close()
	r, err := NewWithHTTP(ts.Client()).Permissions(context.Background(), ts.URL, "github_pat_x", []string{"dono/api"})
	if err != nil || strings.Contains(states(r), "missing") {
		t.Errorf("%s %v", states(r), err)
	}
}

func TestPermissoesComTokenRecusado(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer ts.Close()
	if _, err := NewWithHTTP(ts.Client()).Permissions(context.Background(), ts.URL, "ruim", nil); err == nil {
		t.Fatal("token recusado deveria falhar")
	}
}

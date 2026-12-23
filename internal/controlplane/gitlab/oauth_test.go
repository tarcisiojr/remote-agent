package gitlab

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"remote-agents/internal/controlplane/scm"
)

// O token do OAuth não tem a rota dos pessoais: os escopos vêm de outra.
func TestPermissoesDoOAuthNoGitLab(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/oauth/token/info" && r.Header.Get("Authorization") == "Bearer acesso" {
			_, _ = w.Write([]byte(`{"scope":["api","write_repository"]}`))
			return
		}
		t.Errorf("pediu %s: um 401 ali faria a plataforma renovar o acesso sem precisar", r.URL.Path)
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer ts.Close()
	report, err := NewWithHTTP(ts.Client()).Permissions(context.Background(), ts.URL, "acesso", nil)
	if err != nil || report.Kind != "OAuth" || len(report.Permissions) != len(gitlabKeys) {
		t.Fatalf("%+v %v", report, err)
	}
	for _, p := range report.Permissions {
		if p.State != scm.PermissionGranted {
			t.Errorf("%+v", p)
		}
	}
}

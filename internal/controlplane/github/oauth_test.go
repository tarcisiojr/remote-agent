package github

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// O relatório diz o que falta no App e o que ficou fora da instalação.
func TestPermissoesDoApp(t *testing.T) {
	installations := ""
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Header.Get("Authorization") != "Bearer ghu_ana":
			w.WriteHeader(http.StatusUnauthorized)
		case r.URL.Path == "/api/v3/user/installations":
			_, _ = w.Write([]byte(`{"installations":[` + installations + `]}`))
		case strings.EqualFold(r.URL.Path, "/api/v3/repos/acme/api"):
			_, _ = w.Write([]byte(`{}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer ts.Close()
	const full = `{"account":{"login":"acme"},"permissions":{"contents":"write","pull_requests":"write","issues":"write","organization_projects":"admin","workflows":"write","actions":"read"}}`
	const personal = `{"account":{"login":"ana","type":"User"},"permissions":{"contents":"write","pull_requests":"write","issues":"write","workflows":"write","actions":"read"}}`
	const some = `{"account":{"login":"ana"},"permissions":{"contents":"write","pull_requests":"read"}}`
	for name, c := range map[string]struct {
		installations string
		repos         []string
		want, detail  string
	}{
		"sem instalação":              {"", nil, "missing missing missing missing missing missing", "não está instalado"},
		"completa":                    {full, []string{"acme/api"}, "granted granted granted granted granted granted", "Contents"},
		"fora da instalação":          {full, []string{"acme/api", "acme/web"}, "missing granted granted granted granted granted", "não alcança acme/web"},
		"organização e conta pessoal": {full + "," + personal, nil, "granted granted granted granted granted granted", "Projects"},
		"só conta pessoal":            {personal, nil, "granted granted granted missing granted granted", "token clássico"},
		"permissão a menos":           {full + "," + some, nil, "granted missing missing missing missing missing", "escrita em ana"},
		"falta só em outra conta":     {full + "," + some, []string{"Acme/api"}, "granted granted granted granted granted granted", "Contents"},
	} {
		installations = c.installations
		report, err := NewWithHTTP(ts.Client()).Permissions(context.Background(), ts.URL, "ghu_ana", c.repos)
		states, details := []string{}, ""
		for _, p := range report.Permissions {
			states, details = append(states, p.State), details+p.Detail
		}
		if err != nil || strings.Join(states, " ") != c.want || !strings.Contains(details, c.detail) {
			t.Errorf("%s: %+v %v", name, report, err)
		}
	}
	if _, err := NewWithHTTP(ts.Client()).Permissions(context.Background(), ts.URL, "ghu_outra", nil); err == nil {
		t.Error("token que não vale")
	}
}

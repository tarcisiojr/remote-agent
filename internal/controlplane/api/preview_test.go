package api

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"strings"
	"testing"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/preview"
)

type noPorts struct{}

func (noPorts) DialPort(context.Context, string, int) (net.Conn, error) {
	return nil, errors.New("sem rede no teste")
}

func TestPreviewSoParaODonoComASandboxLigada(t *testing.T) {
	proxy := preview.New(preview.Config{Domain: "preview.localhost", Key: testKey}, noPorts{},
		func(context.Context, string, string) error { return nil })
	h := newHarnessWith(t, Config{PublicURL: "/", Preview: proxy})
	anaC := h.login(t, ana)
	_, body := do(t, anaC, http.MethodPost, h.ts.URL+"/api/v1/sandboxes", `{"blueprint":"linux-claude"}`, csrf)
	var sb cp.Sandbox
	_ = json.Unmarshal([]byte(body), &sb)
	h.svc.Wait()
	path := h.ts.URL + "/api/v1/sandboxes/" + sb.ID + "/previews"

	status, body := do(t, anaC, http.MethodPost, path, `{"port":8090}`, csrf)
	var out struct {
		URL string `json:"url"`
	}
	_ = json.Unmarshal([]byte(body), &out)
	if status != http.StatusOK || !strings.HasPrefix(out.URL, "http://"+sb.ID+"-8090.preview.localhost"+preview.LoginPath) {
		t.Fatalf("link: %d %s", status, body)
	}
	if status, _ := do(t, anaC, http.MethodPost, path, `{"port":0}`, csrf); status != http.StatusBadRequest {
		t.Fatalf("porta inválida: %d", status)
	}
	if status, _ := do(t, h.login(t, bia), http.MethodPost, path, `{"port":8090}`, csrf); status != http.StatusNotFound {
		t.Fatalf("outra pessoa: %d", status)
	}
	// O administrador vê a sandbox, mas não entra na aplicação dela.
	if status, _ := do(t, h.login(t, ops), http.MethodPost, path, `{"port":8090}`, csrf); status != http.StatusForbidden {
		t.Fatalf("administrador: %d", status)
	}

	// Os endereços de preview não chegam à API, mesmo num caminho dela.
	req, _ := http.NewRequest(http.MethodGet, h.ts.URL+"/api/v1/me", nil)
	req.Host = sb.ID + "-8090.preview.localhost"
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized || resp.Header.Get("Content-Security-Policy") != "default-src 'none'" {
		t.Fatalf("preview: %d %v", resp.StatusCode, resp.Header)
	}

	if _, err := h.svc.Suspend(context.Background(), cp.User{ID: sb.OwnerID}, sb.ID); err != nil {
		t.Fatal(err)
	}
	h.svc.Wait()
	if status, _ := do(t, anaC, http.MethodPost, path, `{"port":8090}`, csrf); status != http.StatusConflict {
		t.Fatalf("sandbox desligada: %d", status)
	}
}

func TestPreviewDesligado(t *testing.T) {
	h := newHarness(t)
	anaC := h.login(t, ana)
	_, body := do(t, anaC, http.MethodPost, h.ts.URL+"/api/v1/sandboxes", `{"blueprint":"linux-claude"}`, csrf)
	var sb cp.Sandbox
	_ = json.Unmarshal([]byte(body), &sb)
	h.svc.Wait()
	status, body := do(t, anaC, http.MethodPost, h.ts.URL+"/api/v1/sandboxes/"+sb.ID+"/previews", `{"port":8090}`, csrf)
	if status != http.StatusNotFound || !strings.Contains(body, "preview_disabled") {
		t.Fatalf("%d %s", status, body)
	}
}

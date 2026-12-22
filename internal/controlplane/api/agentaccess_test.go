package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"remote-agents/internal/agenttoken"
	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/protocol"
)

// agentCall é o Relay chamando em nome da sandbox.
func agentCall(t *testing.T, method, url, sandbox, body string) *http.Response {
	t.Helper()
	req, _ := http.NewRequest(method, url, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := (&http.Client{Transport: asRelay{sandbox: sandbox}}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { resp.Body.Close() })
	return resp
}

func TestRenovacaoSoAtendeORelay(t *testing.T) {
	h := newHarness(t)
	sb := newSandbox(t, h, h.login(t, ana))
	keys := agenttoken.Keys{Current: testKey}
	next, _ := keys.NewCredential(sb.ID, 5) // como a de um banco restaurado
	body := func(c string) string {
		data, _ := json.Marshal(protocol.RenewRequest{Credential: c})
		return string(data)
	}
	boot, renew := h.ts.URL+protocol.PlatformBootPath, h.ts.URL+protocol.PlatformRenewPath
	if got := agentCall(t, http.MethodGet, boot, sb.ID, ""); got.StatusCode != http.StatusNoContent {
		t.Errorf("token do ambiente: %d", got.StatusCode)
	}
	resp := agentCall(t, http.MethodPost, renew, sb.ID, body(next))
	var reply protocol.RenewReply
	if err := json.NewDecoder(resp.Body).Decode(&reply); err != nil || resp.StatusCode != http.StatusOK || resp.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("%d %v", resp.StatusCode, err)
	}
	if c, err := keys.Verify(reply.Token, time.Now()); err != nil || c.SandboxID != sb.ID || reply.ExpiresIn != 3600 {
		t.Errorf("token: %+v %v", c, err)
	}
	// Recusas não dizem o motivo, e nunca são 404: para o Relay, isso é um control
	// plane sem estas rotas.
	for what, got := range map[string]*http.Response{
		"token do ambiente depois de renovar": agentCall(t, http.MethodGet, boot, sb.ID, ""),
		"sandbox que não existe":              agentCall(t, http.MethodGet, boot, "sbx-nada", ""),
		"credencial de outra":                 agentCall(t, http.MethodPost, renew, "sbx-nada", body(next)),
		"credencial inventada":                agentCall(t, http.MethodPost, renew, sb.ID, body("x")),
	} {
		if got.StatusCode != http.StatusForbidden {
			t.Errorf("%s: %d", what, got.StatusCode)
		}
	}
	if got := agentCall(t, http.MethodPost, renew, sb.ID, "{"); got.StatusCode != http.StatusBadRequest {
		t.Errorf("corpo inválido: %d", got.StatusCode)
	}
	for _, r := range [][2]string{{http.MethodGet, boot}, {http.MethodPost, renew}} {
		req, _ := http.NewRequest(r[0], r[1], strings.NewReader(body(reply.Credential)))
		req.Header.Set(protocol.SandboxHeader, sb.ID)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Errorf("%s sem ser o Relay: %d", r[1], resp.StatusCode)
		}
	}
	entries, _ := h.store.PageAudit(context.Background(), cp.PageQuery{Limit: 50})
	for _, e := range entries {
		if strings.Contains(e.Detail, "r1.") || strings.Contains(e.Detail, "v2.") {
			t.Errorf("credencial na auditoria: %+v", e)
		}
	}
}

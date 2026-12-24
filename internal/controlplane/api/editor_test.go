package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/coder/websocket"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/auth"
	"remote-agents/internal/controlplane/editor"
)

// echoSandbox é o Relay com uma sandbox que devolve o que recebe.
type echoSandbox struct{}

func (echoSandbox) Editor(ctx context.Context, sandboxID string) (*websocket.Conn, error) {
	if sandboxID == "sbx-antiga" {
		return nil, cp.ErrEditorOutdated
	}
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer c.CloseNow()
		for {
			typ, data, err := c.Read(context.Background())
			if err != nil {
				return
			}
			_ = c.Write(context.Background(), typ, data)
		}
	}))
	context.AfterFunc(ctx, ts.Close)
	c, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(ts.URL, "http"), nil)
	return c, err
}

func TestEditorPelaAPI(t *testing.T) {
	ctx := context.Background()
	h := newHarness(t)
	c := h.login(t, ana)
	_, body := do(t, c, http.MethodPost, h.ts.URL+"/api/v1/sandboxes", `{"blueprint":"linux-claude"}`, csrf)
	var sb cp.Sandbox
	_ = json.Unmarshal([]byte(body), &sb)
	h.svc.Wait()
	mine, program := h.ts.URL+"/api/v1/sandboxes/"+sb.ID+"/editor", h.ts.URL+"/api/v1/editor/"

	if status, body := do(t, c, http.MethodPost, mine, "", csrf); status != http.StatusForbidden || !strings.Contains(body, "editor_not_allowed") {
		t.Fatalf("de fábrica, desligado: %d %s", status, body)
	}
	if err := h.store.SetOrganization(ctx, cp.Organization{Name: "Acme", Policy: cp.TeamPolicy{Sandbox: cp.SandboxRules{Editor: new(true)}}}); err != nil {
		t.Fatal(err)
	}
	if status, _ := do(t, c, http.MethodPost, mine, "", nil); status != http.StatusForbidden {
		t.Errorf("outro site pede um código: %d", status)
	}
	newCode := func() string {
		t.Helper()
		status, body := do(t, c, http.MethodPost, mine, "", csrf)
		var code editor.Code
		if err := json.Unmarshal([]byte(body), &code); status != http.StatusCreated || err != nil || code.Code == "" {
			t.Fatalf("código: %d %s", status, body)
		}
		return code.Code
	}

	// Daqui em diante, sem o cookie: é o programa na máquina da pessoa.
	nobody := &http.Client{}
	status, body := do(t, nobody, http.MethodPost, program+"access", `{"code":"`+newCode()+`","device":"linux/amd64"}`, nil)
	var credential editor.Credential
	if err := json.Unmarshal([]byte(body), &credential); status != http.StatusCreated || err != nil || credential.SandboxID != sb.ID {
		t.Fatalf("credencial: %d %s", status, body)
	}
	for what, call := range map[string]string{"access": `{"code":"rac_errado"}`} {
		if status, body := do(t, nobody, http.MethodPost, program+what, call, nil); status != http.StatusUnauthorized || !strings.Contains(body, "editor_access_ended") {
			t.Errorf("código errado: %d %s", status, body)
		}
	}
	if err := h.store.SetAPITokenPolicy(ctx, cp.APITokenPolicy{Enabled: true, MaxDays: 90}); err != nil {
		t.Fatal(err)
	}
	_, body = do(t, c, http.MethodPost, h.ts.URL+"/api/v1/tokens", `{"name":"CI","scopes":["sandboxes:write"],"expiresInDays":1}`, csrf)
	var api struct{ Secret string }
	if err := json.Unmarshal([]byte(body), &api); err != nil || api.Secret == "" {
		t.Fatalf("token de API: %s", body)
	}
	if status, body := do(t, nobody, http.MethodPost, program+"access", `{"code":"`+newCode()+`"}`, map[string]string{"Authorization": "Bearer " + api.Secret}); status != http.StatusForbidden || !strings.Contains(body, "token_not_allowed") {
		t.Errorf("com um token de API, nem o código certo: %d %s", status, body)
	}
	if _, resp, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(program, "http")+"connect", &websocket.DialOptions{HTTPHeader: http.Header{"Authorization": {"Bearer " + api.Secret}}}); err == nil || resp == nil || resp.StatusCode != http.StatusForbidden {
		t.Errorf("com um token de API, a conexão diz que ele não serve: %v", err)
	}
	if status, _ := do(t, nobody, http.MethodPost, program+"access", `{`, nil); status != http.StatusBadRequest {
		t.Errorf("corpo inválido: %d", status)
	}

	bearer := map[string]string{"Authorization": "Bearer " + credential.Token}
	dial := func(header http.Header) (*websocket.Conn, *http.Response, error) {
		return websocket.Dial(t.Context(), "ws"+strings.TrimPrefix(program, "http")+"connect", &websocket.DialOptions{HTTPHeader: header})
	}
	signed := http.Header{"Authorization": {bearer["Authorization"]}}
	conn, _, err := dial(signed)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseNow()
	_ = conn.Write(ctx, websocket.MessageBinary, []byte("SSH-2.0"))
	if _, data, err := conn.Read(t.Context()); err != nil || string(data) != "SSH-2.0" {
		t.Fatalf("%q %v", data, err)
	}
	for name, header := range map[string]http.Header{
		"sem credencial": {}, "inventada": {"Authorization": {"Bearer rae_x"}}, "de outro site": {"Authorization": signed["Authorization"], "Origin": {"https://mau.example.com"}},
	} {
		if _, resp, err := dial(header); err == nil || resp == nil || resp.StatusCode != http.StatusUnauthorized && resp.StatusCode != http.StatusForbidden {
			t.Errorf("%s: %v", name, err)
		}
	}
	if status, _ := do(t, nobody, http.MethodGet, program+"connect", "", bearer); status != http.StatusUpgradeRequired {
		t.Errorf("sem WebSocket: %d", status)
	}
	// A credencial do editor não serve em mais nada.
	if status, _ := do(t, nobody, http.MethodGet, h.ts.URL+"/api/v1/sandboxes/"+sb.ID, "", bearer); status != http.StatusUnauthorized {
		t.Errorf("a credencial abriu outra rota: %d", status)
	}

	state := func() (out editorState) {
		t.Helper()
		status, body := do(t, c, http.MethodGet, mine, "", nil)
		if err := json.Unmarshal([]byte(body), &out); status != http.StatusOK || err != nil {
			t.Fatalf("estado: %d %s", status, body)
		}
		return out
	}
	got := state()
	if !got.Allowed.Value || got.Seconds.Value != 8*3600 || len(got.Accesses) != 1 || got.Accesses[0].Connections != 1 || got.Accesses[0].Device != "linux/amd64" {
		t.Fatalf("%+v", got)
	}
	for name, id := range map[string]auth.Identity{"outra pessoa": bia, "quem administra": ops} {
		other := h.login(t, id)
		for _, call := range []struct{ method, url string }{{http.MethodGet, mine}, {http.MethodPost, mine}, {http.MethodDelete, mine + "/" + got.Accesses[0].ID}} {
			if status, _ := do(t, other, call.method, call.url, "", csrf); status != http.StatusNotFound {
				t.Errorf("%s, %s: %d", name, call.method, status)
			}
		}
	}
	if status, body := do(t, c, http.MethodDelete, mine+"/"+got.Accesses[0].ID, "", csrf); status != http.StatusNoContent {
		t.Fatalf("cortar: %d %s", status, body)
	}
	if _, _, err := conn.Read(t.Context()); websocket.CloseStatus(err) != websocket.StatusPolicyViolation {
		t.Errorf("o corte derruba a conexão: %v", err)
	}
	if status, _ := do(t, nobody, http.MethodDelete, program+"access", "", bearer); status != http.StatusUnauthorized {
		t.Errorf("já acabou: %d", status)
	}
	if status, _ := do(t, c, http.MethodDelete, mine+"/edt-x", "", csrf); status != http.StatusNotFound {
		t.Errorf("acesso que não existe: %d", status)
	}

	_, body = do(t, nobody, http.MethodPost, program+"access", `{"code":"`+newCode()+`"}`, nil)
	_ = json.Unmarshal([]byte(body), &credential)
	if status, body := do(t, nobody, http.MethodDelete, program+"access", "", map[string]string{"Authorization": "Bearer " + credential.Token}); status != http.StatusNoContent {
		t.Errorf("o programa sai: %d %s", status, body)
	}
	if list := state().Accesses; len(list) != 0 {
		t.Errorf("sobrou: %+v", list)
	}
}

func TestRecusasDoEditor(t *testing.T) {
	for want, err := range map[string]error{
		"409 editor_connections": editor.ErrTooMany, "409 sandbox_outdated": cp.ErrEditorOutdated, "401 unauthenticated": cp.ErrLoginEnded,
	} {
		rec := httptest.NewRecorder()
		writeDomainError(rec, errors.Join(err))
		status, code, _ := strings.Cut(want, " ")
		if rec.Result().Status[:3] != status || !strings.Contains(rec.Body.String(), code) {
			t.Errorf("%s: %d %s", want, rec.Code, rec.Body)
		}
	}
}

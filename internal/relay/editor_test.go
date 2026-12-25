package relay

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"remote-agents/internal/agenttoken"
	"remote-agents/internal/protocol"
)

// O control plane precisa saber quando o último editor saiu, e a sandbox não pode adiar isso.
func TestQuandoOUltimoEditorSaiu(t *testing.T) {
	h := NewHub()
	at := time.Unix(1000, 0)
	h.now = func() time.Time { return at }
	seen := func() time.Time { t.Helper(); return *h.List()[0].EditorSeenAt }
	first := &agentSession{info: SandboxInfo{ID: "sbx-1", Editor: true}}
	h.register(first)
	if start := at; !seen().Equal(start) {
		t.Errorf("o Relay acabou de subir: %v", seen())
	}
	at = at.Add(time.Hour)
	h.unregister(first)
	h.register(&agentSession{info: SandboxInfo{ID: "sbx-1", Editor: true}})
	if !seen().Equal(time.Unix(1000, 0)) {
		t.Errorf("reconectar não adia: %v", seen())
	}
	one, two := h.openEditor("sbx-1"), h.openEditor("sbx-1")
	one()
	if !seen().Equal(time.Unix(1000, 0)) || h.List()[0].Editors != 1 {
		t.Errorf("ainda há um: %+v", h.List()[0])
	}
	two()
	if !seen().Equal(at) || h.List()[0].Editors != 0 {
		t.Errorf("o último saiu: %+v", h.List()[0])
	}
	h.register(&agentSession{info: SandboxInfo{ID: "sbx-0"}})
	if h.List()[0].EditorSeenAt != nil {
		t.Error("a que não aceita editores não tem o que contar")
	}
}

// O ambiente do editor no navegador liga para o Relay com um token só dele: não é uma sandbox em
// lista nenhuma, da plataforma só alcança o git e cai no prazo ou quando o acesso é cortado.
func TestAmbienteDoEditorNoNavegador(t *testing.T) {
	keys := agenttoken.Keys{Current: testKey}
	a := newAccessRelay(t, keys)
	token := a.issue(t, keys, agenttoken.Editor, "wed-1", time.Hour)
	first := a.connect(t, token, "wed-1")
	if list := a.srv.Hub().List(); len(list) != 0 || a.srv.Hub().Count() != 0 {
		t.Errorf("apareceu entre as sandboxes: %+v", list)
	}
	if tools, git := a.status(t, token); tools != http.StatusUnauthorized || git != http.StatusOK {
		t.Errorf("só o git: ferramentas %d, git %d", tools, git)
	}
	if status := a.revoke(t, "wed-1", fmt.Sprintf(`{"before":%d}`, a.clock().UnixMilli())); status != http.StatusNoContent {
		t.Fatalf("cortar: %d", status)
	}
	waitFor(t, func() bool { return !a.srv.Hub().Has("wed-1") })
	if _, resp, err := websocket.Dial(testCtx(t), wsURL(a.ts, "/v1/agent/connect"), authHeader(token)); err == nil || resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("o token cortado ainda vale: %v", err)
	}
	if _, git := a.status(t, token); git != http.StatusUnauthorized {
		t.Errorf("o token cortado ainda serve ao git: %d", git)
	}
	first.CloseNow()
}

// O git do editor vai em nome dele, e não de uma sandbox ou sessão que ele diga ser. Nenhuma
// outra rota o aceita, e a sandbox não consegue se passar por um editor.
func TestOEditorSoAlcancaOGit(t *testing.T) {
	platform := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = fmt.Fprintf(w, "%s%v%v%v", r.URL.Path, r.Header.Values(protocol.EditorHeader), r.Header.Values(protocol.SandboxHeader), r.Header.Values(protocol.SessionHeader))
	}))
	defer platform.Close()
	ts := platformRelay(t, platform.URL)
	editor, err := (agenttoken.Keys{Current: testKey}).Issue(agenttoken.Editor, "wed-1", time.Hour, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	call := func(method, path, token string) (int, string) {
		t.Helper()
		req, _ := http.NewRequest(method, ts.URL+path, strings.NewReader("{}"))
		req.SetBasicAuth(protocol.GitSessionPrefix+"s1", token)
		req.Header.Set(protocol.EditorHeader, "wed-vitima")
		req.Header.Set(protocol.SandboxHeader, "sbx-vitima")
		req.Header.Set(protocol.SessionHeader, "s2")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(body)
	}
	git := protocol.AgentGitPath + "github.com/a/b.git/info/refs"
	if _, got := call(http.MethodGet, git, editor); got != "/internal/git/github.com/a/b.git/info/refs[wed-1][wed-1][]" {
		t.Errorf("o git do editor: %q", got)
	}
	if _, got := call(http.MethodGet, git, tok("sbx-a")); got != "/internal/git/github.com/a/b.git/info/refs[][sbx-a][s1]" {
		t.Errorf("a sandbox se passou por um editor: %q", got)
	}
	for _, route := range [][2]string{
		{http.MethodPost, protocol.AgentMCPPath}, {http.MethodPost, protocol.AgentMCPServersPath + "mcp-1"},
		{http.MethodGet, protocol.AgentProfilePath}, {http.MethodPost, protocol.AgentProfilePath}, {http.MethodGet, protocol.AgentVariablesPath},
		{http.MethodPost, protocol.AgentGitPath + "../mcp"},
	} {
		if status, body := call(route[0], route[1], editor); status == http.StatusOK && !strings.HasPrefix(body, protocol.PlatformGitPath) {
			t.Errorf("%v: %d %s", route, status, body)
		}
	}
}

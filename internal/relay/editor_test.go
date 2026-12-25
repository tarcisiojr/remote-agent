package relay

import (
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/coder/websocket"

	"remote-agents/internal/agenttoken"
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
// lista nenhuma, não fala com a plataforma e cai no prazo ou quando o acesso é cortado.
func TestAmbienteDoEditorNoNavegador(t *testing.T) {
	keys := agenttoken.Keys{Current: testKey}
	a := newAccessRelay(t, keys)
	token := a.issue(t, keys, agenttoken.Editor, "wed-1", time.Hour)
	first := a.connect(t, token, "wed-1")
	if list := a.srv.Hub().List(); len(list) != 0 || a.srv.Hub().Count() != 0 {
		t.Errorf("apareceu entre as sandboxes: %+v", list)
	}
	if tools, git := a.status(t, token); tools != http.StatusUnauthorized || git != http.StatusUnauthorized {
		t.Errorf("alcançou a plataforma: ferramentas %d, git %d", tools, git)
	}
	if status := a.revoke(t, "wed-1", fmt.Sprintf(`{"before":%d}`, a.clock().UnixMilli())); status != http.StatusNoContent {
		t.Fatalf("cortar: %d", status)
	}
	waitFor(t, func() bool { return !a.srv.Hub().Has("wed-1") })
	if _, resp, err := websocket.Dial(testCtx(t), wsURL(a.ts, "/v1/agent/connect"), authHeader(token)); err == nil || resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("o token cortado ainda vale: %v", err)
	}
	first.CloseNow()
}

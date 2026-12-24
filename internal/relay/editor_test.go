package relay

import (
	"testing"
	"time"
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

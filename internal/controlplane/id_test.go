package controlplane_test

import (
	"strings"
	"testing"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/protocol"
)

func TestIDsNaoSaoEnumeraveis(t *testing.T) {
	seen := map[string]bool{}
	for range 1000 {
		id := cp.NewID("sbx-")
		if len(id) != len("sbx-")+26 || !strings.HasPrefix(id, "sbx-") || !protocol.ValidID(id) || seen[id] {
			t.Fatalf("identificador: %q", id)
		}
		seen[id] = true
	}
}

package network

import (
	"strings"
	"testing"

	"remote-agents/internal/controlplane/memstore"
	"remote-agents/internal/protocol"
)

// Um item ruim não leva junto as recusas das outras sandboxes: o banco grava todas de uma vez.
func TestRecusaInvalidaEIgnorada(t *testing.T) {
	s, _ := newService(t, memstore.New())
	blocked := []protocol.EgressBlock{{Host: "evil.example", Count: 1, LastAt: now}}
	for _, host := range []string{strings.Repeat("a", 5000) + ".example", "a\x00b.example", ""} {
		blocked = append(blocked, protocol.EgressBlock{Host: host, Count: 1, LastAt: now})
	}
	if _, err := s.Sync(t.Context(), protocol.EgressSync{Base: []string{"pypi.org"}, Blocked: blocked}); err != nil {
		t.Fatal(err)
	}
	list, err := s.Blocks(t.Context())
	if err != nil || len(list) != 1 || list[0].Host != "evil.example" {
		t.Fatalf("guardadas: %d %v", len(list), err)
	}
}

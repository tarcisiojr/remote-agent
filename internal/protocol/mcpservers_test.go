package protocol

import (
	"errors"
	"testing"
)

func TestServidoresMCPDoPerfil(t *testing.T) {
	p := Profile{MCPServers: []MCPServer{{ID: "mcp-1", Name: "docs"}}}
	p.Hash = p.Digest()
	if err := p.Check(); err != nil {
		t.Fatal(err)
	}
	// Um agentd mais antigo não conhece os servidores: a conta dele precisa dar igual.
	if p.Digest() != (Profile{}).Digest() {
		t.Error("os servidores entraram no hash")
	}
	for _, bad := range []MCPServer{{ID: "mcp-1", Name: PlatformMCPServer}, {ID: "mcp-1", Name: "Docs"}, {ID: "mcp-1", Name: ""}, {ID: "../git", Name: "docs"}, {Name: "docs"}} {
		p.MCPServers = []MCPServer{bad}
		if err := p.Check(); !errors.Is(err, ErrInvalidMessage) {
			t.Errorf("%+v: %v", bad, err)
		}
	}
}

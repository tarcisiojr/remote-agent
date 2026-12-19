package memstore

import (
	"testing"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/storetest"
)

func TestContrato(t *testing.T) {
	storetest.Run(t, func(*testing.T) cp.Store { return New() })
}

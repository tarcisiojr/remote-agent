package memstore

import (
	"testing"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/storetest"
)

func TestContrato(t *testing.T) {
	storetest.Run(t, func(*testing.T) cp.Store {
		s := New()
		s.SSOIssuer = storetest.SSOIssuer
		return s
	})
}

func TestGruposQuandoOSSOMuda(t *testing.T) {
	s := New()
	storetest.RunSSOGroups(t, s, func(issuer string) { s.SSOIssuer = issuer })
}

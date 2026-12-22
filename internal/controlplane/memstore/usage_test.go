package memstore

import (
	"testing"
	"time"

	"remote-agents/internal/controlplane/storetest"
)

func TestContratoDoUso(t *testing.T) {
	storetest.RunUsage(t, func(*testing.T) storetest.UsageBench {
		s := New()
		return storetest.UsageBench{Store: s, Elapse: func(_ *testing.T, d time.Duration) { s.ElapseUsage(d) }}
	})
}

func TestContratoDosOrcamentos(t *testing.T) {
	storetest.RunBudgets(t, func(*testing.T) storetest.UsageBench {
		s := New()
		return storetest.UsageBench{Store: s, Elapse: func(_ *testing.T, d time.Duration) { s.ElapseUsage(d) }}
	})
}

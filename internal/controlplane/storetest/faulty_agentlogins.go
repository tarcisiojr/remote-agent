package storetest

import (
	"context"

	cp "remote-agents/internal/controlplane"
)

func (f *Faulty) AgentLogins(ctx context.Context, userID string) ([]cp.AgentLogin, error) {
	return query(f, "AgentLogins", func() ([]cp.AgentLogin, error) { return f.Store.AgentLogins(ctx, userID) })
}

func (f *Faulty) PutAgentLogin(ctx context.Context, userID string, l cp.AgentLogin) error {
	return run(f, "PutAgentLogin", func() error { return f.Store.PutAgentLogin(ctx, userID, l) })
}

package storetest

import (
	"context"

	cp "remote-agents/internal/controlplane"
)

func (f *Faulty) MCPLogins(ctx context.Context, userID string) ([]cp.MCPLogin, error) {
	return query(f, "MCPLogins", func() ([]cp.MCPLogin, error) { return f.Store.MCPLogins(ctx, userID) })
}

func (f *Faulty) MCPServerLogins(ctx context.Context, serverID string) ([]cp.MCPLogin, error) {
	return query(f, "MCPServerLogins", func() ([]cp.MCPLogin, error) { return f.Store.MCPServerLogins(ctx, serverID) })
}

func (f *Faulty) GetMCPLogin(ctx context.Context, serverID, userID string) (cp.MCPLogin, error) {
	return query(f, "GetMCPLogin", func() (cp.MCPLogin, error) { return f.Store.GetMCPLogin(ctx, serverID, userID) })
}

func (f *Faulty) PutMCPLogin(ctx context.Context, l cp.MCPLogin) error {
	return run(f, "PutMCPLogin", func() error { return f.Store.PutMCPLogin(ctx, l) })
}

func (f *Faulty) DeleteMCPLogin(ctx context.Context, id string) error {
	return run(f, "DeleteMCPLogin", func() error { return f.Store.DeleteMCPLogin(ctx, id) })
}

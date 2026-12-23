package storetest

import (
	"context"

	cp "remote-agents/internal/controlplane"
)

func (f *Faulty) MCPServers(ctx context.Context, refs []cp.ProfileRef) ([]cp.MCPServer, error) {
	return query(f, "MCPServers", func() ([]cp.MCPServer, error) { return f.Store.MCPServers(ctx, refs) })
}

func (f *Faulty) GetMCPServer(ctx context.Context, id string) (cp.MCPServer, error) {
	return query(f, "GetMCPServer", func() (cp.MCPServer, error) { return f.Store.GetMCPServer(ctx, id) })
}

func (f *Faulty) CreateMCPServer(ctx context.Context, s cp.MCPServer, limit int) error {
	return run(f, "CreateMCPServer", func() error { return f.Store.CreateMCPServer(ctx, s, limit) })
}

func (f *Faulty) UpdateMCPServer(ctx context.Context, s cp.MCPServer) error {
	return run(f, "UpdateMCPServer", func() error { return f.Store.UpdateMCPServer(ctx, s) })
}

func (f *Faulty) ReadyMCPServer(ctx context.Context, id string) error {
	return run(f, "ReadyMCPServer", func() error { return f.Store.ReadyMCPServer(ctx, id) })
}

func (f *Faulty) SetMCPServerTools(ctx context.Context, id string, seen map[string]string, changed []string, noticed bool) error {
	return run(f, "SetMCPServerTools", func() error { return f.Store.SetMCPServerTools(ctx, id, seen, changed, noticed) })
}

func (f *Faulty) DeleteMCPServer(ctx context.Context, id string) error {
	return run(f, "DeleteMCPServer", func() error { return f.Store.DeleteMCPServer(ctx, id) })
}

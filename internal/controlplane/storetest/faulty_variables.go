package storetest

import (
	"context"

	cp "remote-agents/internal/controlplane"
)

func (f *Faulty) OwnVariables(ctx context.Context, ownerID string) ([]cp.Variable, error) {
	return query(f, "OwnVariables", func() ([]cp.Variable, error) { return f.Store.OwnVariables(ctx, ownerID) })
}

func (f *Faulty) TeamVariables(ctx context.Context, teamID string) ([]cp.Variable, error) {
	return query(f, "TeamVariables", func() ([]cp.Variable, error) { return f.Store.TeamVariables(ctx, teamID) })
}

func (f *Faulty) GetVariable(ctx context.Context, id string) (cp.Variable, error) {
	return query(f, "GetVariable", func() (cp.Variable, error) { return f.Store.GetVariable(ctx, id) })
}

func (f *Faulty) PutVariable(ctx context.Context, v cp.Variable, limit int) (saved cp.Variable, created bool, err error) {
	err = run(f, "PutVariable", func() (err error) {
		saved, created, err = f.Store.PutVariable(ctx, v, limit)
		return err
	})
	return saved, created, err
}

func (f *Faulty) ConfirmVariable(ctx context.Context, id, savedBy string) (cp.Variable, error) {
	return query(f, "ConfirmVariable", func() (cp.Variable, error) { return f.Store.ConfirmVariable(ctx, id, savedBy) })
}

func (f *Faulty) EmptyVariable(ctx context.Context, id string) error {
	return run(f, "EmptyVariable", func() error { return f.Store.EmptyVariable(ctx, id) })
}

func (f *Faulty) SetTriggerVariables(ctx context.Context, id string, c cp.VariableChoice) error {
	return run(f, "SetTriggerVariables", func() error { return f.Store.SetTriggerVariables(ctx, id, c) })
}

func (f *Faulty) ReleaseVariable(ctx context.Context, sandboxID, name string, on bool) error {
	return run(f, "ReleaseVariable", func() error { return f.Store.ReleaseVariable(ctx, sandboxID, name, on) })
}

func (f *Faulty) DeleteVariable(ctx context.Context, id string) error {
	return run(f, "DeleteVariable", func() error { return f.Store.DeleteVariable(ctx, id) })
}

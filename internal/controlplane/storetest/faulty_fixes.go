package storetest

import (
	"context"
	"time"

	cp "remote-agents/internal/controlplane"
)

func (f *Faulty) SetTriggerFix(ctx context.Context, id string, fix *cp.TriggerFix) error {
	return run(f, "SetTriggerFix", func() error { return f.Store.SetTriggerFix(ctx, id, fix) })
}

func (f *Faulty) GetTask(ctx context.Context, id string) (cp.Task, error) {
	return query(f, "GetTask", func() (cp.Task, error) { return f.Store.GetTask(ctx, id) })
}

func (f *Faulty) PutFix(ctx context.Context, fix cp.ChangeFix) (int, error) {
	return query(f, "PutFix", func() (int, error) { return f.Store.PutFix(ctx, fix) })
}

func (f *Faulty) GetFix(ctx context.Context, id string) (cp.ChangeFix, error) {
	return query(f, "GetFix", func() (cp.ChangeFix, error) { return f.Store.GetFix(ctx, id) })
}

func (f *Faulty) DueFixes(ctx context.Context, now time.Time, limit int) ([]cp.ChangeFix, error) {
	return query(f, "DueFixes", func() ([]cp.ChangeFix, error) { return f.Store.DueFixes(ctx, now, limit) })
}

func (f *Faulty) WakeFixes(ctx context.Context, triggerID, branch string, at time.Time) (int, error) {
	return query(f, "WakeFixes", func() (int, error) { return f.Store.WakeFixes(ctx, triggerID, branch, at) })
}

func (f *Faulty) HeldFixes(ctx context.Context) ([]cp.ChangeFix, error) {
	return query(f, "HeldFixes", func() ([]cp.ChangeFix, error) { return f.Store.HeldFixes(ctx) })
}

func (f *Faulty) SendingFixes(ctx context.Context) ([]cp.ChangeFix, error) {
	return query(f, "SendingFixes", func() ([]cp.ChangeFix, error) { return f.Store.SendingFixes(ctx) })
}

func (f *Faulty) TaskFixes(ctx context.Context, taskIDs []string) ([]cp.ChangeFix, error) {
	return query(f, "TaskFixes", func() ([]cp.ChangeFix, error) { return f.Store.TaskFixes(ctx, taskIDs) })
}

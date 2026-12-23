package storetest

import (
	"context"
	"time"

	cp "remote-agents/internal/controlplane"
)

func (f *Faulty) Upkeep(ctx context.Context, id string) (cp.Upkeep, error) {
	return query(f, "Upkeep", func() (cp.Upkeep, error) { return f.Store.Upkeep(ctx, id) })
}

func (f *Faulty) ListUpkeep(ctx context.Context) ([]cp.Upkeep, error) {
	return query(f, "ListUpkeep", func() ([]cp.Upkeep, error) { return f.Store.ListUpkeep(ctx) })
}

func (f *Faulty) SaveUpkeep(ctx context.Context, u cp.Upkeep) error {
	return run(f, "SaveUpkeep", func() error { return f.Store.SaveUpkeep(ctx, u) })
}

func (f *Faulty) AdvanceUpkeep(ctx context.Context, id string, from *time.Time, next time.Time) (bool, error) {
	return query(f, "AdvanceUpkeep", func() (bool, error) { return f.Store.AdvanceUpkeep(ctx, id, from, next) })
}

func (f *Faulty) PauseUpkeep(ctx context.Context, id, reason string) (bool, error) {
	return query(f, "PauseUpkeep", func() (bool, error) { return f.Store.PauseUpkeep(ctx, id, reason) })
}

func (f *Faulty) StartRun(ctx context.Context, r cp.BlueprintRun, v *cp.BlueprintVersion) error {
	return run(f, "StartRun", func() error { return f.Store.StartRun(ctx, r, v) })
}

func (f *Faulty) MoveRun(ctx context.Context, r cp.BlueprintRun, from string) (bool, error) {
	return query(f, "MoveRun", func() (bool, error) { return f.Store.MoveRun(ctx, r, from) })
}

func (f *Faulty) FinishRun(ctx context.Context, r cp.BlueprintRun, end cp.RunEnd) (bool, error) {
	return query(f, "FinishRun", func() (bool, error) { return f.Store.FinishRun(ctx, r, end) })
}

func (f *Faulty) ActiveRuns(ctx context.Context) ([]cp.BlueprintRun, error) {
	return query(f, "ActiveRuns", func() ([]cp.BlueprintRun, error) { return f.Store.ActiveRuns(ctx) })
}

func (f *Faulty) ListRuns(ctx context.Context, id string) ([]cp.BlueprintRun, error) {
	return query(f, "ListRuns", func() ([]cp.BlueprintRun, error) { return f.Store.ListRuns(ctx, id) })
}

func (f *Faulty) GetRun(ctx context.Context, blueprintID, id string) (cp.BlueprintRun, error) {
	return query(f, "GetRun", func() (cp.BlueprintRun, error) { return f.Store.GetRun(ctx, blueprintID, id) })
}

func (f *Faulty) UntestedVersions(ctx context.Context) ([]cp.BlueprintVersion, error) {
	return query(f, "UntestedVersions", func() ([]cp.BlueprintVersion, error) { return f.Store.UntestedVersions(ctx) })
}

func (f *Faulty) RejectedBlueprints(ctx context.Context) ([]string, error) {
	return query(f, "RejectedBlueprints", func() ([]string, error) { return f.Store.RejectedBlueprints(ctx) })
}

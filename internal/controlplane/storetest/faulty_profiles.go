package storetest

import (
	"context"

	cp "remote-agents/internal/controlplane"
)

func (f *Faulty) ProfilePolicy(ctx context.Context) (cp.ProfilePolicy, error) {
	return query(f, "ProfilePolicy", func() (cp.ProfilePolicy, error) { return f.Store.ProfilePolicy(ctx) })
}

func (f *Faulty) SetProfilePolicy(ctx context.Context, p cp.ProfilePolicy) error {
	return run(f, "SetProfilePolicy", func() error { return f.Store.SetProfilePolicy(ctx, p) })
}

func (f *Faulty) TeamProfilePolicy(ctx context.Context, teamID string) (cp.TeamProfilePolicy, error) {
	return query(f, "TeamProfilePolicy", func() (cp.TeamProfilePolicy, error) { return f.Store.TeamProfilePolicy(ctx, teamID) })
}

func (f *Faulty) SetTeamProfilePolicy(ctx context.Context, teamID string, p cp.TeamProfilePolicy) error {
	return run(f, "SetTeamProfilePolicy", func() error { return f.Store.SetTeamProfilePolicy(ctx, teamID, p) })
}

func (f *Faulty) ListProfileItems(ctx context.Context, refs []cp.ProfileRef, files bool) ([]cp.ProfileItem, error) {
	return query(f, "ListProfileItems", func() ([]cp.ProfileItem, error) { return f.Store.ListProfileItems(ctx, refs, files) })
}

func (f *Faulty) GetProfileItem(ctx context.Context, id string, version int) (cp.ProfileItem, error) {
	return query(f, "GetProfileItem", func() (cp.ProfileItem, error) { return f.Store.GetProfileItem(ctx, id, version) })
}

func (f *Faulty) ProfileVersions(ctx context.Context, id string) ([]cp.ProfileVersion, error) {
	return query(f, "ProfileVersions", func() ([]cp.ProfileVersion, error) { return f.Store.ProfileVersions(ctx, id) })
}

func (f *Faulty) SaveProfileItem(ctx context.Context, item cp.ProfileItem, limits cp.ProfilePolicy) error {
	return run(f, "SaveProfileItem", func() error { return f.Store.SaveProfileItem(ctx, item, limits) })
}

func (f *Faulty) SetProfileItemState(ctx context.Context, id string, enabled, required bool) error {
	return run(f, "SetProfileItemState", func() error { return f.Store.SetProfileItemState(ctx, id, enabled, required) })
}

func (f *Faulty) DeleteProfileItem(ctx context.Context, id string) error {
	return run(f, "DeleteProfileItem", func() error { return f.Store.DeleteProfileItem(ctx, id) })
}

func (f *Faulty) DismissedProfileItems(ctx context.Context, userID string) ([]string, error) {
	return query(f, "DismissedProfileItems", func() ([]string, error) { return f.Store.DismissedProfileItems(ctx, userID) })
}

func (f *Faulty) DismissProfileItem(ctx context.Context, userID, id string, dismissed bool) error {
	return run(f, "DismissProfileItem", func() error { return f.Store.DismissProfileItem(ctx, userID, id, dismissed) })
}

func (f *Faulty) SandboxProfile(ctx context.Context, sandboxID string) (cp.SandboxProfile, error) {
	return query(f, "SandboxProfile", func() (cp.SandboxProfile, error) { return f.Store.SandboxProfile(ctx, sandboxID) })
}

func (f *Faulty) SetSandboxProfile(ctx context.Context, p cp.SandboxProfile) error {
	return run(f, "SetSandboxProfile", func() error { return f.Store.SetSandboxProfile(ctx, p) })
}

func (f *Faulty) CountPlaybookUse(ctx context.Context, id string) error {
	return run(f, "CountPlaybookUse", func() error { return f.Store.CountPlaybookUse(ctx, id) })
}

func (f *Faulty) PlaybookTriggers(ctx context.Context, id string) ([]cp.Trigger, error) {
	return query(f, "PlaybookTriggers", func() ([]cp.Trigger, error) { return f.Store.PlaybookTriggers(ctx, id) })
}

func (f *Faulty) FirstPrompt(ctx context.Context, sandboxID string) (cp.FirstPrompt, error) {
	return query(f, "FirstPrompt", func() (cp.FirstPrompt, error) { return f.Store.FirstPrompt(ctx, sandboxID) })
}

func (f *Faulty) SetFirstPrompt(ctx context.Context, sandboxID string, p cp.FirstPrompt) error {
	return run(f, "SetFirstPrompt", func() error { return f.Store.SetFirstPrompt(ctx, sandboxID, p) })
}

func (f *Faulty) TakeFirstPrompt(ctx context.Context, sandboxID string) (cp.FirstPrompt, error) {
	return query(f, "TakeFirstPrompt", func() (cp.FirstPrompt, error) { return f.Store.TakeFirstPrompt(ctx, sandboxID) })
}

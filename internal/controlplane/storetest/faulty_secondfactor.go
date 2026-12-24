package storetest

import (
	"context"
	"time"

	cp "remote-agents/internal/controlplane"
)

func (f *Faulty) SecondFactor(ctx context.Context, userID string) (cp.SecondFactor, error) {
	return query(f, "SecondFactor", func() (cp.SecondFactor, error) { return f.Store.SecondFactor(ctx, userID) })
}

func (f *Faulty) PendingFactor(ctx context.Context, userID string) (cp.SecondFactor, error) {
	return query(f, "PendingFactor", func() (cp.SecondFactor, error) { return f.Store.PendingFactor(ctx, userID) })
}

func (f *Faulty) PutPendingFactor(ctx context.Context, pending cp.SecondFactor) (string, error) {
	return query(f, "PutPendingFactor", func() (string, error) { return f.Store.PutPendingFactor(ctx, pending) })
}

func (f *Faulty) TryFactor(ctx context.Context, id string, now time.Time) (cp.FactorTries, error) {
	return query(f, "TryFactor", func() (cp.FactorTries, error) { return f.Store.TryFactor(ctx, id, now) })
}

func (f *Faulty) UseFactorStep(ctx context.Context, id string, step int64) error {
	return run(f, "UseFactorStep", func() error { return f.Store.UseFactorStep(ctx, id, step) })
}

func (f *Faulty) ActivateFactor(ctx context.Context, a cp.FactorActivation) (cp.DroppedAccess, error) {
	return query(f, "ActivateFactor", func() (cp.DroppedAccess, error) { return f.Store.ActivateFactor(ctx, a) })
}

func (f *Faulty) SetRecoveryCodes(ctx context.Context, factorID string, hashes []string) error {
	return run(f, "SetRecoveryCodes", func() error { return f.Store.SetRecoveryCodes(ctx, factorID, hashes) })
}

func (f *Faulty) UseRecoveryCode(ctx context.Context, userID, hash string) (int, error) {
	return query(f, "UseRecoveryCode", func() (int, error) { return f.Store.UseRecoveryCode(ctx, userID, hash) })
}

func (f *Faulty) DeleteFactors(ctx context.Context, userID string, endLogins bool) ([]string, error) {
	return query(f, "DeleteFactors", func() ([]string, error) { return f.Store.DeleteFactors(ctx, userID, endLogins) })
}

func (f *Faulty) CreateLoginStep(ctx context.Context, token string, l cp.LoginStep) error {
	return run(f, "CreateLoginStep", func() error { return f.Store.CreateLoginStep(ctx, token, l) })
}

func (f *Faulty) TryLoginStep(ctx context.Context, token string, now time.Time, most int) (cp.LoginStep, error) {
	return query(f, "TryLoginStep", func() (cp.LoginStep, error) { return f.Store.TryLoginStep(ctx, token, now, most) })
}

func (f *Faulty) GetLoginStep(ctx context.Context, token string, now time.Time) (cp.LoginStep, error) {
	return query(f, "GetLoginStep", func() (cp.LoginStep, error) { return f.Store.GetLoginStep(ctx, token, now) })
}

func (f *Faulty) EndLoginStep(ctx context.Context, token string) error {
	return run(f, "EndLoginStep", func() error { return f.Store.EndLoginStep(ctx, token) })
}

func (f *Faulty) SweepLoginSteps(ctx context.Context, now time.Time) error {
	return run(f, "SweepLoginSteps", func() error { return f.Store.SweepLoginSteps(ctx, now) })
}

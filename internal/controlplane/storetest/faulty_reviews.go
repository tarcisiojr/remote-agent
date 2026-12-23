package storetest

import (
	"context"
	"time"

	cp "remote-agents/internal/controlplane"
)

func (f *Faulty) SetTriggerReview(ctx context.Context, id string, r *cp.TriggerReview) error {
	return run(f, "SetTriggerReview", func() error { return f.Store.SetTriggerReview(ctx, id, r) })
}

func (f *Faulty) PutReview(ctx context.Context, r cp.Review) (int, error) {
	return query(f, "PutReview", func() (int, error) { return f.Store.PutReview(ctx, r) })
}

func (f *Faulty) FindReview(ctx context.Context, repo string, iid int) (cp.Review, error) {
	return query(f, "FindReview", func() (cp.Review, error) { return f.Store.FindReview(ctx, repo, iid) })
}

func (f *Faulty) GetReview(ctx context.Context, id string) (cp.Review, error) {
	return query(f, "GetReview", func() (cp.Review, error) { return f.Store.GetReview(ctx, id) })
}

func (f *Faulty) OpenReviews(ctx context.Context) ([]cp.Review, error) {
	return query(f, "OpenReviews", func() ([]cp.Review, error) { return f.Store.OpenReviews(ctx) })
}

func (f *Faulty) TriggerReviews(ctx context.Context, triggerID string, since time.Time, limit int) ([]cp.Review, error) {
	return query(f, "TriggerReviews", func() ([]cp.Review, error) { return f.Store.TriggerReviews(ctx, triggerID, since, limit) })
}

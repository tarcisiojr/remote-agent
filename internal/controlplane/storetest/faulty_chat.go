package storetest

import (
	"context"
	"time"

	cp "remote-agents/internal/controlplane"
)

func (f *Faulty) ChatChannels(ctx context.Context) ([]cp.ChatChannel, error) {
	return query(f, "ChatChannels", func() ([]cp.ChatChannel, error) { return f.Store.ChatChannels(ctx) })
}

func (f *Faulty) PutChatChannel(ctx context.Context, c cp.ChatChannel) error {
	return run(f, "PutChatChannel", func() error { return f.Store.PutChatChannel(ctx, c) })
}

func (f *Faulty) DeleteChatChannel(ctx context.Context, service string) error {
	return run(f, "DeleteChatChannel", func() error { return f.Store.DeleteChatChannel(ctx, service) })
}

func (f *Faulty) NoteChatChannel(ctx context.Context, service string, received, sent bool, failure string, at time.Time) error {
	return run(f, "NoteChatChannel", func() error { return f.Store.NoteChatChannel(ctx, service, received, sent, failure, at) })
}

func (f *Faulty) PutChatCode(ctx context.Context, userID, service, hash string, expires time.Time) error {
	return run(f, "PutChatCode", func() error { return f.Store.PutChatCode(ctx, userID, service, hash, expires) })
}

func (f *Faulty) TakeChatCode(ctx context.Context, hash string, l cp.ChatLink) (cp.ChatLink, error) {
	return query(f, "TakeChatCode", func() (cp.ChatLink, error) { return f.Store.TakeChatCode(ctx, hash, l) })
}

func (f *Faulty) ChatLinks(ctx context.Context, userID string) ([]cp.ChatLink, error) {
	return query(f, "ChatLinks", func() ([]cp.ChatLink, error) { return f.Store.ChatLinks(ctx, userID) })
}

func (f *Faulty) ChatAccount(ctx context.Context, service, account string) (cp.ChatLink, error) {
	return query(f, "ChatAccount", func() (cp.ChatLink, error) { return f.Store.ChatAccount(ctx, service, account) })
}

func (f *Faulty) DeleteChatLink(ctx context.Context, userID, service string) error {
	return run(f, "DeleteChatLink", func() error { return f.Store.DeleteChatLink(ctx, userID, service) })
}

func (f *Faulty) ChatThreads(ctx context.Context, filter cp.ChatThreadFilter) ([]cp.ChatThread, error) {
	return query(f, "ChatThreads", func() ([]cp.ChatThread, error) { return f.Store.ChatThreads(ctx, filter) })
}

func (f *Faulty) PutChatThread(ctx context.Context, t cp.ChatThread) error {
	return run(f, "PutChatThread", func() error { return f.Store.PutChatThread(ctx, t) })
}

func (f *Faulty) TakeChatMessage(ctx context.Context, m cp.ChatMessage, since time.Time) (int, error) {
	return query(f, "TakeChatMessage", func() (int, error) { return f.Store.TakeChatMessage(ctx, m, since) })
}

func (f *Faulty) EndChatMessage(ctx context.Context, service, id string) error {
	return run(f, "EndChatMessage", func() error { return f.Store.EndChatMessage(ctx, service, id) })
}

func (f *Faulty) LostChatMessages(ctx context.Context, service string, stuck time.Time, except []string, limit int) ([]cp.ChatMessage, error) {
	return query(f, "LostChatMessages", func() ([]cp.ChatMessage, error) {
		return f.Store.LostChatMessages(ctx, service, stuck, except, limit)
	})
}

func (f *Faulty) ForgetChatMessages(ctx context.Context, old time.Time) (int, error) {
	return query(f, "ForgetChatMessages", func() (int, error) { return f.Store.ForgetChatMessages(ctx, old) })
}

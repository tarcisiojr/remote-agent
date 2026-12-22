package controlplane_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/cptest"
	"remote-agents/internal/protocol"
)

// O agente escreve as datas da sessão: uma no futuro não quebra a lista nem
// adia a suspensão.
func TestDataDoFuturoVindaDaSandbox(t *testing.T) {
	ctx := context.Background()
	live := &cptest.Live{}
	e := cptest.Setup(t, live, nil)
	c := &clock{at: time.Now()}
	e.Svc.UseClock(c.now)
	setLimits(t, e, func(l *cp.Limits) { l.IdleSuspend = 3600 })
	sb := cptest.RunningSandbox(t, e)
	c.add(time.Minute)
	far := time.Date(9999, 12, 31, 23, 59, 59, 0, time.UTC)
	session := protocol.SessionInfo{Name: "s", CreatedAt: far, LastActivity: far, Alert: &protocol.SessionAlert{Kind: protocol.AlertDone, At: far}}
	live.Connected = []cp.LiveSandbox{{ID: sb.ID, Sessions: []protocol.SessionInfo{session}}}
	list, err := e.Svc.List(ctx, e.Ana)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := json.Marshal(list); err != nil {
		t.Fatalf("a lista inteira não vira JSON: %v", err)
	}
	got := list[0].Sessions[0]
	if now := c.now(); !got.CreatedAt.Equal(now) || !got.LastActivity.Equal(now) || !got.Alert.At.Equal(now) {
		t.Fatalf("nada aconteceu depois de agora: %+v", got)
	}
	if !session.Alert.At.Equal(far) || !live.Connected[0].Sessions[0].LastActivity.Equal(far) {
		t.Fatal("a fonte não é alterada")
	}
	if at := list[0].Lifecycle.SuspendAt; at == nil || !at.Equal(c.now().Add(time.Hour)) {
		t.Fatalf("suspensão: %v", at)
	}

	live.Err = errors.New("relay fora")
	if _, err := e.Svc.SuspendIdle(ctx); !errors.Is(err, live.Err) {
		t.Fatalf("sem a lista: %v", err)
	}
}

package telemetry

import (
	"context"
	"testing"
	"time"

	"remote-agents/internal/standby"
)

// oneTurn é uma vez que ninguém disputa, com duas reservas à espera.
type oneTurn struct{ since time.Time }

func (o oneTurn) Watch(context.Context, string, bool) (standby.Turn, int, error) {
	return standby.Turn{Released: true}, 0, nil
}

func (o oneTurn) Take(_ context.Context, _ standby.Turn, id string) (standby.Turn, error) {
	return standby.Turn{Epoch: 1, Holder: id, Since: o.since}, nil
}
func (oneTurn) Renew(context.Context, standby.Turn) (int, error) { return 2, nil }
func (oneTurn) Release(context.Context, standby.Turn) error      { return nil }

func TestPapelDaReplicaNasMetricas(t *testing.T) {
	f := setup()
	elector := &standby.Elector{Ledger: oneTurn{time.Unix(1700000000, 0)}, ID: "a", TTL: standby.MinTTL, Log: quiet, Able: func(context.Context) error { return nil }}
	Turn(f.reg, elector.Lease)
	f.has(t, "active 0")
	lease, err := elector.Acquire(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	go lease.Keep(ctx)
	for lease.Reserves() == 0 && t.Context().Err() == nil {
		time.Sleep(10 * time.Millisecond)
	}
	f.has(t, "active 1", "active_since_timestamp_seconds 1.7e+09", "standby_replicas 2")
}

package storetest

import (
	"errors"
	"reflect"
	"testing"
	"time"

	cp "remote-agents/internal/controlplane"
)

func testImageCleanup(t *testing.T, s cp.Store) {
	if c, err := s.ImageCleanup(ctx); err != nil || !reflect.DeepEqual(c, cp.ImageCleanup{Mode: cp.CleanupOff}) {
		t.Fatalf("nasce desligada: %+v %v", c, err)
	}
	at, hour := time.Date(2026, 12, 1, 3, 0, 0, 0, time.UTC), 3
	want := cp.ImageCleanup{Mode: cp.CleanupReport, LastRunAt: &at, LastError: "a", CompactHour: &hour, TimeZone: "America/Sao_Paulo", CompactAt: &at, StoppedAt: &at,
		CompactedAt: &at, CompactError: "b", Pending: true, PendingBytes: 9, Probe: "c", CompactDoubt: "d", CompactTries: 2}
	if _, err := s.UpdateImageCleanup(ctx, func(c *cp.ImageCleanup) error { *c = want; return nil }); err != nil {
		t.Fatal(err)
	}
	refused := errors.New("não")
	if _, err := s.UpdateImageCleanup(ctx, func(c *cp.ImageCleanup) error { c.Mode = cp.CleanupDelete; return refused }); !errors.Is(err, refused) {
		t.Fatalf("o erro de quem muda volta: %v", err)
	}
	got, err := s.ImageCleanup(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []**time.Time{&got.LastRunAt, &got.CompactAt, &got.StoppedAt, &got.CompactedAt} {
		utc := (*p).UTC()
		*p = &utc
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("gravada: %+v", got)
	}

	day := 24 * time.Hour
	sync := func(at time.Time, list ...cp.ImageLeftover) {
		t.Helper()
		if err := s.SyncImageLeftovers(ctx, list, at); err != nil {
			t.Fatal(err)
		}
	}
	first := func(ref string) time.Time {
		t.Helper()
		list, err := s.ImageLeftovers(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, l := range list {
			if l.Ref == ref {
				return l.FirstSeen.UTC()
			}
		}
		return time.Time{}
	}
	sync(at, cp.ImageLeftover{Ref: "b:1", Digest: "x", Bytes: 5, Layer: "l"}, cp.ImageLeftover{Ref: "a:1", Digest: "y"}, cp.ImageLeftover{Ref: "c:1", Digest: "z"})
	if list, err := s.ImageLeftovers(ctx); err != nil || len(list) != 3 || list[0].Ref != "a:1" || list[1].Bytes != 5 || list[1].Layer != "l" || list[1].Digest != "x" {
		t.Fatalf("por nome: %+v %v", list, err)
	}
	sync(at.Add(day), cp.ImageLeftover{Ref: "b:1", Digest: "x", Bytes: 6}, cp.ImageLeftover{Ref: "a:1", Digest: "outro"})
	if first("b:1") != at || first("a:1") != at.Add(day) || !first("c:1").IsZero() {
		t.Fatalf("a mesma conserva a data; outro conteúdo recomeça; a que voltou a ser usada sai: %v %v %v", first("b:1"), first("a:1"), first("c:1"))
	}
	sync(at.Add(2*day), cp.ImageLeftover{Ref: "c:1", Digest: "z"})
	if first("c:1") != at.Add(2*day) || !first("b:1").IsZero() {
		t.Fatalf("quem sai da lista e volta recomeça: %v", first("c:1"))
	}
	for range 2 { // repetir não muda nada
		if err := s.DeleteImageLeftover(ctx, "c:1"); err != nil || !first("c:1").IsZero() {
			t.Fatalf("apagada: %v", err)
		}
	}
	sync(at)
}

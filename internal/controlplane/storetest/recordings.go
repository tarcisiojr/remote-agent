package storetest

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	cp "remote-agents/internal/controlplane"
)

func testRecordings(t *testing.T, s cp.Store) {
	ctx := context.Background()
	at := time.Now().UTC().Truncate(time.Second)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	ana, err := s.UpsertUser(ctx, cp.User{Subject: "a", Email: "ana@x.com", Name: "Ana", Role: cp.RoleDev})
	must(err)
	bia, err := s.UpsertUser(ctx, cp.User{Subject: "b", Email: "bia@x.com", Name: "Bia", Role: cp.RoleDev})
	must(err)
	must(s.CreateSandbox(ctx, cp.Sandbox{ID: "sbx-1", OwnerID: ana.ID, Blueprint: "linux", State: cp.StateRunning}, cp.Quota{}))
	create := func(id, owner, sandbox, session string, n int) error {
		start := at.Add(time.Duration(n) * time.Minute)
		return s.CreateRecording(ctx, cp.Recording{
			ID: id, OwnerID: owner, SandboxID: sandbox, SandboxTitle: "Loja", Session: session, Teams: []string{"loja"}, SessionCreatedAt: at,
			StartedAt: start, KeepUntil: start.Add(24 * time.Hour), Key: []byte("chave " + id),
		})
	}
	expect := func(what string, f cp.RecordingFilter, want string) {
		t.Helper()
		list, err := s.Recordings(ctx, f)
		got := []string{}
		for _, r := range list {
			got = append(got, r.ID)
		}
		if err != nil || strings.Join(got, " ") != want {
			t.Errorf("%s: %v %v, esperado %q", what, got, err, want)
		}
	}
	must(create("r1", ana.ID, "sbx-1", "s1", 1))
	if err := create("r2", ana.ID, "sbx-1", "s1", 2); !errors.Is(err, cp.ErrConflict) {
		t.Errorf("duas gravações na mesma sessão: %v", err)
	}
	must(create("r3", ana.ID, "sbx-1", "s2", 3))
	must(create("r4", bia.ID, "sbx-2", "s1", 4))

	must(s.AppendRecording(ctx, "r1", 0, []byte("um"), 100, 1500))
	must(s.AppendRecording(ctx, "r1", 1, []byte("dois"), 50, 1200)) // o tempo não volta
	for name, err := range map[string]error{
		"repetido":  s.AppendRecording(ctx, "r1", 1, []byte("x"), 1, 1),
		"pulado":    s.AppendRecording(ctx, "r1", 3, []byte("x"), 1, 1),
		"de nenhum": s.AppendRecording(ctx, "nada", 0, []byte("x"), 1, 1),
	} {
		if !errors.Is(err, cp.ErrConflict) {
			t.Errorf("pedaço %s: %v", name, err)
		}
	}
	must(s.AppendRecording(ctx, "r4", 0, []byte("bia"), 7, 1))
	if person, all, err := s.RecordingBytes(ctx, ana.ID); err != nil || person != 150 || all != 157 {
		t.Errorf("tamanho: %d %d %v", person, all, err)
	}

	end := at.Add(time.Hour)
	if ended, err := s.EndRecording(ctx, "r1", end, cp.RecordingStopped); err != nil || !ended {
		t.Errorf("fim: %t %v", ended, err)
	}
	if ended, err := s.EndRecording(ctx, "r1", end.Add(time.Hour), cp.RecordingLost); err != nil || ended {
		t.Errorf("o segundo fim: %t %v", ended, err)
	}
	if err := s.AppendRecording(ctx, "r1", 2, []byte("x"), 1, 1); !errors.Is(err, cp.ErrConflict) {
		t.Errorf("pedaço depois do fim: %v", err)
	}
	must(create("r5", ana.ID, "sbx-1", "s1", 5)) // a mesma sessão, de novo

	expect("todas, da mais nova", cp.RecordingFilter{}, "r5 r4 r3 r1")
	expect("abertas", cp.RecordingFilter{Open: true}, "r5 r4 r3")
	expect("de uma pessoa", cp.RecordingFilter{OwnerID: bia.ID}, "r4")
	expect("de uma sessão", cp.RecordingFilter{SandboxID: "sbx-1", Session: "s1"}, "r5 r1")
	list, err := s.Recordings(ctx, cp.RecordingFilter{ID: "r1"})
	if err != nil || len(list) != 1 {
		t.Fatalf("pelo id: %+v %v", list, err)
	}
	r := list[0]
	if r.OwnerID != ana.ID || r.SandboxID != "sbx-1" || r.SandboxTitle != "Loja" || r.Session != "s1" || len(r.Teams) != 1 || r.Teams[0] != "loja" ||
		!r.SessionCreatedAt.Equal(at) || !r.StartedAt.Equal(at.Add(time.Minute)) || !r.KeepUntil.Equal(at.Add(24*time.Hour+time.Minute)) ||
		r.EndedAt == nil || !r.EndedAt.Equal(end) || r.End != cp.RecordingStopped || r.Bytes != 150 || r.DurationMS != 1500 || r.Chunks != 2 || string(r.Key) != "chave r1" {
		t.Errorf("gravação: %+v", r)
	}
	if data, err := s.RecordingChunk(ctx, "r1", 1); err != nil || string(data) != "dois" {
		t.Errorf("pedaço: %q %v", data, err)
	}
	for _, seq := range []int{-1, 2} {
		if _, err := s.RecordingChunk(ctx, "r1", seq); !errors.Is(err, cp.ErrNotFound) {
			t.Errorf("pedaço %d: %v", seq, err)
		}
	}

	// A gravação dura mais que a sandbox.
	must(s.DeleteSandbox(ctx, "sbx-1"))
	expect("depois da sandbox", cp.RecordingFilter{SandboxID: "sbx-1"}, "r5 r3 r1")
	if gone, err := s.DeleteRecording(ctx, "r1"); err != nil || !gone {
		t.Errorf("apagar: %t %v", gone, err)
	}
	if gone, err := s.DeleteRecording(ctx, "r1"); err != nil || gone {
		t.Errorf("apagar de novo: %t %v", gone, err)
	}
	if _, err := s.RecordingChunk(ctx, "r1", 0); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("o conteúdo da apagada: %v", err)
	}
	expect("sem a apagada", cp.RecordingFilter{OwnerID: ana.ID}, "r5 r3")
}

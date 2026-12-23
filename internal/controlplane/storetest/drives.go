package storetest

import (
	"errors"
	"testing"
	"time"

	cp "remote-agents/internal/controlplane"
)

func testDrives(t *testing.T, s cp.Store) {
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	person := func(name string) string {
		u, err := s.UpsertUser(ctx, cp.User{Subject: "drive|" + name, Email: name + "@x.com", Name: name, Role: cp.RoleDev})
		must(err)
		return u.ID
	}
	ana, bia, caio := person("ana"), person("bia"), person("caio")
	for _, id := range []string{"sbx-1", "sbx-2"} {
		must(s.CreateSandbox(ctx, cp.Sandbox{ID: id, OwnerID: ana, Blueprint: "linux", State: cp.StateRunning}, cp.Quota{}))
	}
	at := time.Now().UTC().Truncate(time.Second)
	put := func(id, sandbox, share, user string, until time.Time) (cp.SessionDrive, error) {
		return s.PutSessionDrive(ctx, cp.SessionDrive{ID: id, SandboxID: sandbox, Session: "main", ShareID: share, UserID: user, CreatedAt: at, ExpiresAt: until})
	}
	count := func(f cp.DriveFilter) int {
		t.Helper()
		list, err := s.SessionDrives(ctx, f)
		must(err)
		return len(list)
	}

	_, err := put("drv-1", "sbx-1", "shr-bia", bia, at.Add(time.Hour))
	must(err)
	renewed, err := put("drv-2", "sbx-1", "shr-bia", bia, at.Add(2*time.Hour))
	if err != nil || renewed.ID != "drv-1" || !renewed.ExpiresAt.Equal(at.Add(2*time.Hour)) || renewed.Session != "main" || renewed.UserID != bia {
		t.Errorf("renovar: %+v %v", renewed, err)
	}
	if _, err := put("drv-3", "sbx-1", "shr-caio", caio, at.Add(time.Hour)); !errors.Is(err, cp.ErrConflict) {
		t.Errorf("duas pessoas na mesma sandbox: %v", err)
	}
	if _, err := put("drv-4", "sbx-nao", "shr-x", caio, at.Add(time.Hour)); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("sandbox que não existe: %v", err)
	}
	_, err = put("drv-5", "sbx-2", "shr-caio", caio, at.Add(time.Hour))
	must(err)
	for want, f := range map[int]cp.DriveFilter{2: {}, 1: {SandboxID: "sbx-1"}, 0: {ID: "drv-1", ShareID: "shr-caio"}} {
		if got := count(f); got != want {
			t.Errorf("%+v: %d, esperado %d", f, got, want)
		}
	}

	must(s.MarkDriveTyped(ctx, "drv-1", at.Add(time.Minute)))
	must(s.MarkDriveTyped(ctx, "drv-1", at.Add(time.Hour)))
	gone, err := s.EndSessionDrives(ctx, cp.DriveFilter{ShareID: "shr-bia"}, at.Add(2*time.Minute), "retomado")
	if err != nil || len(gone) != 1 || gone[0].ID != "drv-1" || gone[0].TypedAt == nil || !gone[0].TypedAt.Equal(at.Add(time.Minute)) ||
		gone[0].EndedAt == nil || !gone[0].EndedAt.Equal(at.Add(2*time.Minute)) || gone[0].Reason != "retomado" {
		t.Errorf("encerrar: %+v %v", gone, err)
	}
	if again, err := s.EndSessionDrives(ctx, cp.DriveFilter{ID: "drv-1"}, at, "de novo"); err != nil || len(again) != 0 {
		t.Errorf("encerrou duas vezes: %+v %v", again, err)
	}
	for _, id := range []string{"drv-1", "drv-nao"} {
		if err := s.MarkDriveTyped(ctx, id, at); !errors.Is(err, cp.ErrNotFound) {
			t.Errorf("digitar em %s: %v", id, err)
		}
	}

	// Quem digitou fica, na ordem e uma vez só; quem só recebeu o controle, não.
	_, err = put("drv-6", "sbx-1", "shr-caio", caio, at.Add(time.Hour))
	must(err)
	names := func(want ...string) {
		t.Helper()
		list, err := s.SandboxDrivers(ctx, "sbx-1")
		must(err)
		if len(list) != len(want) {
			t.Fatalf("quem conduziu: %+v, esperado %v", list, want)
		}
		for i, u := range list {
			if u.Name != want[i] || u.Email != want[i]+"@x.com" || u.ID == "" {
				t.Errorf("quem conduziu: %+v, esperado %v", list, want)
			}
		}
	}
	names("bia")
	must(s.MarkDriveTyped(ctx, "drv-6", at.Add(5*time.Minute)))
	if gone, err := s.EndSessionDrives(ctx, cp.DriveFilter{}, at.Add(6*time.Minute), "reinício"); err != nil || len(gone) != 2 {
		t.Errorf("encerrar tudo: %+v %v", gone, err)
	}
	_, err = put("drv-7", "sbx-1", "shr-bia-2", bia, at.Add(time.Hour))
	must(err)
	must(s.MarkDriveTyped(ctx, "drv-7", at.Add(7*time.Minute)))
	names("bia", "caio")

	// A sandbox que continua o trabalho leva quem digitou, e nenhum controle em vigor.
	must(s.CreateSandbox(ctx, cp.Sandbox{ID: "sbx-3", OwnerID: ana, Blueprint: "linux", State: cp.StateRunning}, cp.Quota{}))
	for range 2 {
		must(s.CopySandboxDrivers(ctx, "sbx-1", "sbx-3", at.Add(8*time.Minute)))
	}
	if list, err := s.SandboxDrivers(ctx, "sbx-3"); err != nil || len(list) != 2 || list[0].Name != "bia" || list[1].Name != "caio" {
		t.Errorf("quem conduziu a anterior: %+v %v", list, err)
	}
	if n := count(cp.DriveFilter{SandboxID: "sbx-3"}); n != 0 {
		t.Errorf("a sandbox nova nasceu com %d no controle", n)
	}
	if n := count(cp.DriveFilter{SandboxID: "sbx-1"}); n != 1 {
		t.Errorf("a cópia mexeu na anterior: %d", n)
	}
	must(s.CopySandboxDrivers(ctx, "sbx-2", "sbx-3", at)) // só quem digitou
	if list, _ := s.SandboxDrivers(ctx, "sbx-3"); len(list) != 2 {
		t.Errorf("quem não digitou foi junto: %+v", list)
	}

	must(s.DeleteSandbox(ctx, "sbx-1"))
	if list, err := s.SandboxDrivers(ctx, "sbx-3"); err != nil || len(list) != 2 {
		t.Errorf("sumiu com a anterior: %+v %v", list, err)
	}
	if n := count(cp.DriveFilter{SandboxID: "sbx-1"}); n != 0 {
		t.Errorf("a sandbox apagada deixou %d", n)
	}
}

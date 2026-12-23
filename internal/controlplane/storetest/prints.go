package storetest

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	cp "remote-agents/internal/controlplane"
)

func testPrints(t *testing.T, s cp.Store) {
	ctx := context.Background()
	at := time.Now().UTC().Truncate(time.Second)
	ana, err := s.UpsertUser(ctx, cp.User{Subject: "a", Email: "ana@x.com", Name: "Ana", Role: cp.RoleDev})
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(err)
	must(s.CreateTeam(ctx, cp.Team{ID: "loja", Name: "Loja"}))
	must(s.AddMember(ctx, "loja", ana.ID, cp.TeamMember))
	must(s.CreateSandbox(ctx, cp.Sandbox{ID: "sbx-1", OwnerID: ana.ID, Blueprint: "linux", Browser: true, State: cp.StateRunning}, cp.Quota{}))
	if sb, err := s.GetSandbox(ctx, "sbx-1"); err != nil || !sb.Browser {
		t.Errorf("a sandbox não guardou que nasceu com o navegador: %+v %v", sb, err)
	}
	must(s.CreateSandbox(ctx, cp.Sandbox{ID: "sbx-2", OwnerID: ana.ID, TeamID: "loja", Blueprint: "linux", State: cp.StateRunning}, cp.Quota{}))
	add := func(sandbox string, n int) error {
		id := fmt.Sprintf("%s-p%d", sandbox, n)
		return s.AddPrint(ctx, cp.Print{
			ID: id, SandboxID: sandbox, Session: "s1", URL: "http://localhost/", Title: "Loja", MediaType: "image/png", Width: 10, Height: 5, CreatedAt: at.Add(time.Duration(n) * time.Minute),
		}, []byte(id), []byte("mini "+id), 3)
	}
	expect := func(what, sandbox string, since time.Time, want string) {
		t.Helper()
		list, err := s.Prints(ctx, sandbox, since)
		got := []string{}
		for _, p := range list {
			got = append(got, strings.TrimPrefix(p.ID, sandbox+"-"))
		}
		if err != nil || list == nil || strings.Join(got, " ") != want {
			t.Errorf("%s: %v %v, esperado %q", what, got, err, want)
		}
	}
	for n := 1; n <= 4; n++ {
		must(add("sbx-1", n))
	}
	must(add("sbx-2", 1))
	expect("o mais antigo dá lugar ao novo", "sbx-1", at, "p4 p3 p2")
	expect("só os que valem", "sbx-1", at.Add(3*time.Minute), "p4")
	expect("os de cada sandbox", "sbx-2", at, "p1")
	if err := add("sbx-nada", 1); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("de uma sandbox que não existe: %v", err)
	}

	p, image, err := s.PrintImage(ctx, "sbx-1", "sbx-1-p4", at)
	if err != nil || string(image) != "sbx-1-p4" || p.Session != "s1" || p.URL != "http://localhost/" || p.Title != "Loja" || p.MediaType != "image/png" || p.Width != 10 || p.Height != 5 || !p.CreatedAt.Equal(at.Add(4*time.Minute)) {
		t.Errorf("print: %+v %q %v", p, image, err)
	}
	if thumb, err := s.PrintThumb(ctx, "sbx-1", "sbx-1-p4", at); err != nil || string(thumb) != "mini sbx-1-p4" {
		t.Errorf("miniatura: %q %v", thumb, err)
	}
	for name, at := range map[string]struct {
		sandbox string
		since   time.Time
	}{"vencida": {"sbx-1", at.Add(4 * time.Minute)}, "de outra sandbox": {"sbx-2", at}} {
		if _, err := s.PrintThumb(ctx, at.sandbox, "sbx-1-p4", at.since); !errors.Is(err, cp.ErrNotFound) {
			t.Errorf("miniatura %s: %v", name, err)
		}
	}
	for name, get := range map[string]func() (cp.Print, []byte, error){
		"vencido":          func() (cp.Print, []byte, error) { return s.PrintImage(ctx, "sbx-1", "sbx-1-p2", at.Add(2*time.Minute)) },
		"de outra sandbox": func() (cp.Print, []byte, error) { return s.PrintImage(ctx, "sbx-2", "sbx-1-p4", at) },
	} {
		if _, _, err := get(); !errors.Is(err, cp.ErrNotFound) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if err := s.DeletePrint(ctx, "sbx-2", "sbx-1-p4"); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("apagar pela sandbox errada: %v", err)
	}
	must(s.DeletePrint(ctx, "sbx-1", "sbx-1-p4"))
	expect("apagado", "sbx-1", at, "p3 p2")

	// Cada time tem o prazo dele.
	must(s.PrunePrints(ctx, "loja", at.Add(time.Hour)))
	expect("do time, vencidos", "sbx-2", time.Time{}, "")
	expect("os pessoais ficam", "sbx-1", time.Time{}, "p3 p2")
	must(s.PrunePrints(ctx, "", at.Add(2*time.Minute)))
	expect("pessoais, vencidos", "sbx-1", time.Time{}, "p3")

	// Quem troca de sandbox leva os prints, com a data deles.
	must(add("sbx-2", 2))
	must(s.MovePrints(ctx, "sbx-1", "sbx-2"))
	expect("ficaram na anterior", "sbx-1", time.Time{}, "")
	if list, err := s.Prints(ctx, "sbx-2", time.Time{}); err != nil || len(list) != 2 || list[0].ID != "sbx-1-p3" || list[0].SandboxID != "sbx-2" || list[1].ID != "sbx-2-p2" {
		t.Errorf("levados: %+v %v", list, err)
	}
	must(s.MovePrints(ctx, "sbx-2", "sbx-1"))
	if err := s.MovePrints(ctx, "sbx-1", "sbx-nada"); err == nil {
		t.Error("levou os prints para uma sandbox que não existe")
	}
	if list, _ := s.Prints(ctx, "sbx-1", time.Time{}); len(list) != 2 {
		t.Errorf("a troca que falhou perdeu prints: %+v", list)
	}

	must(s.AddPrint(ctx, cp.Print{ID: "antigo", SandboxID: "sbx-1", MediaType: "image/png", CreatedAt: at.Add(time.Hour)}, []byte("x"), nil, 3))
	if thumb, err := s.PrintThumb(ctx, "sbx-1", "antigo", at); err != nil || len(thumb) != 0 {
		t.Errorf("sem miniatura: %q %v", thumb, err)
	}

	must(s.DeleteSandbox(ctx, "sbx-1"))
	expect("somem com a sandbox", "sbx-1", time.Time{}, "")
}

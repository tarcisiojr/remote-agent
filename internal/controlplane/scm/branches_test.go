package scm_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"remote-agents/internal/controlplane/scm"
)

// branchServer responde só o branch padrão; o resto do Client não é chamado.
type branchServer struct {
	scm.Client
	name  string
	err   error
	calls int
}

func (s *branchServer) DefaultBranch(context.Context, string, string, string) (string, error) {
	s.calls++
	return s.name, s.err
}

func TestDefaultBranches(t *testing.T) {
	now := time.Now()
	server := &branchServer{name: "main"}
	branches := scm.NewDefaultBranches(func() time.Time { return now })
	expect := func(step, project, want string, fails bool, calls int) {
		t.Helper()
		got, err := branches.Get(context.Background(), server, "https://git.example.com/", "t", project)
		if got != want || (err != nil) != fails || server.calls != calls {
			t.Fatalf("%s: %q %v, %d chamadas; esperado %q, %d", step, got, err, server.calls, want, calls)
		}
	}
	expect("a primeira pergunta", "acme/app", "main", false, 1)
	expect("a segunda lembra", "Acme/App", "main", false, 1)
	expect("outro repositório pergunta", "acme/site", "main", false, 2)

	server.name, server.err = "", errors.New("fora do ar")
	now = now.Add(5*time.Minute - time.Second)
	expect("dentro do prazo não precisa do servidor", "acme/app", "main", false, 2)
	now = now.Add(time.Second)
	expect("o vencido não serve", "acme/app", "", true, 3)
	expect("a falha não é lembrada", "acme/app", "", true, 4)

	server.err = nil
	expect("repositório vazio", "acme/app", "", false, 5)
	server.name = "feature/x"
	expect("vazio não é lembrado", "acme/app", "feature/x", false, 6)
	expect("e o branch novo é", "acme/app", "feature/x", false, 6)
}

package agentd

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"remote-agents/internal/protocol"
)

// savedRepo é um remoto com README.md e .gitignore no main, um workspace salvo dele e o
// clone de outra pessoa, que muda o remoto.
type savedRepo struct {
	t                  *testing.T
	git                Git
	bare, saved, other string
}

func newSavedRepo(t *testing.T) *savedRepo {
	t.Helper()
	r := &savedRepo{t: t, git: isolatedGit(t), saved: t.TempDir(), other: t.TempDir()}
	r.bare = originRepo(t, r.git)
	r.run(r.other, "clone", r.bare, ".")
	r.identify(r.other)
	r.push(".gitignore", "gerado/\n*.local\n")
	b := Bootstrap{Workdir: r.saved, SandboxID: "sbx-antiga", RepoURL: r.bare, ContextPath: filepath.Join(t.TempDir(), "x"), Git: r.git}
	if err := b.Prepare(context.Background()); err != nil {
		t.Fatal(err)
	}
	r.identify(r.saved)
	return r
}

// identify dá um autor aos commits: a máquina que roda os testes pode não ter um.
func (r *savedRepo) identify(dir string) {
	r.t.Helper()
	r.run(dir, "config", "user.name", "Ana")
	r.run(dir, "config", "user.email", "ana@example.com")
}

func (r *savedRepo) run(dir string, args ...string) string {
	r.t.Helper()
	out, err := r.git(context.Background(), dir, nil, args...)
	if err != nil {
		r.t.Fatal(err)
	}
	return out
}

func (r *savedRepo) write(dir, name, content string) {
	r.t.Helper()
	path := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		r.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		r.t.Fatal(err)
	}
}

func (r *savedRepo) read(name string) string {
	data, _ := os.ReadFile(filepath.Join(r.saved, name))
	return string(data)
}

// push grava um arquivo no main do remoto.
func (r *savedRepo) push(name, content string) {
	r.t.Helper()
	r.write(r.other, name, content)
	r.run(r.other, "add", "-f", name)
	r.run(r.other, "commit", "-m", "muda "+name)
	r.run(r.other, "push", "origin", "HEAD:main")
}

func (r *savedRepo) update(branch string) (SavedUpdate, error) {
	saved := SavedUpdate{}
	err := Bootstrap{
		Workdir: r.saved, SandboxID: "sbx-teste", RepoURL: r.bare, Branch: branch, Trial: true, Saved: &saved,
		ContextPath: filepath.Join(r.t.TempDir(), "x"), Git: r.git, Setup: "cat README.md > preparado.local", SetupLog: filepath.Join(r.t.TempDir(), "setup.log"),
	}.Prepare(context.Background())
	return saved, err
}

func TestWorkspaceSalvoRecebeOCodigoNovoSemPerderNada(t *testing.T) {
	t.Parallel()
	r := newSavedRepo(t)
	r.write(r.saved, "gerado/cache.bin", "dependências")
	r.write(r.saved, "rascunho.txt", "meu")
	r.write(r.saved, ".gitignore", "gerado/\n*.local\n*.tmp\n") // mudança não commitada
	r.push("README.md", "código novo\n")
	got, err := r.update("")
	if err != nil || !got.Done {
		t.Fatalf("%+v %v", got, err)
	}
	if r.run(r.saved, "rev-parse", "HEAD") != r.run(r.other, "rev-parse", "HEAD") || r.read("README.md") != "código novo\n" {
		t.Fatal("deveria estar no commit novo")
	}
	if r.read("preparado.local") != "código novo\n" {
		t.Fatal("a preparação roda sobre o código novo")
	}
	if r.read("gerado/cache.bin") != "dependências" || r.read("rascunho.txt") != "meu" || !strings.Contains(r.read(".gitignore"), "*.tmp") {
		t.Fatal("o que o workspace tinha a mais fica")
	}
	if !strings.Contains(got.Note, "mantidos: 2") || !strings.Contains(got.Note, "rascunho.txt") {
		t.Fatalf("a nota diz o que ficou: %q", got.Note)
	}
	// A sandbox de teste que reinicia no meio confere de novo.
	if got, err := r.update(""); err != nil || !got.Done {
		t.Fatalf("de novo: %+v %v", got, err)
	}
}

func TestWorkspaceSalvoTrocaDeBranch(t *testing.T) {
	t.Parallel()
	r := newSavedRepo(t)
	r.run(r.saved, "checkout", "-b", "agent/issue-1")
	r.write(r.saved, "feito.txt", "x")
	r.run(r.saved, "add", ".")
	r.run(r.saved, "commit", "-m", "feito")
	r.run(r.saved, "push", "origin", "agent/issue-1")
	r.run(r.other, "push", "origin", "--delete", "agent/issue-1") // já mesclado e apagado
	r.push("README.md", "novo\n")
	r.run(r.other, "push", "-f", "origin", "HEAD:refs/heads/dev") // reescrito no remoto
	for _, branch := range []string{"", "dev"} {
		got, err := r.update(branch)
		if err != nil || !got.Done || r.read("README.md") != "novo\n" || !strings.Contains(got.Note, "e passou para") {
			t.Fatalf("%q: %+v %v", branch, got, err)
		}
	}
	if r.run(r.saved, "branch", "--list", "agent/issue-1") == "" {
		t.Fatal("o branch antigo continua no repositório")
	}
}

// O que não dá para manter encerra a atualização, e o workspace fica como estava.
func TestWorkspaceSalvoComConflitoFalha(t *testing.T) {
	for name, c := range map[string]struct {
		local, remote func(r *savedRepo)
		want          string
	}{
		"mudança no mesmo arquivo": {
			func(r *savedRepo) { r.write(r.saved, "README.md", "meu") },
			func(r *savedRepo) { r.push("README.md", "deles") }, "README.md",
		},
		"arquivo novo no mesmo lugar": {
			func(r *savedRepo) { r.write(r.saved, "novo.txt", "meu") },
			func(r *savedRepo) { r.push("novo.txt", "deles") }, "novo.txt",
		},
		"arquivo ignorado no mesmo lugar": {
			func(r *savedRepo) { r.write(r.saved, "config.local", "meu") },
			func(r *savedRepo) { r.push("config.local", "deles") }, "config.local",
		},
		"commit não enviado": {
			func(r *savedRepo) { r.run(r.saved, "commit", "--allow-empty", "-m", "só aqui") },
			func(*savedRepo) {}, "o branch main do workspace salvo tem commits que nunca foram enviados",
		},
		"commit não enviado em outro branch": {
			func(r *savedRepo) {
				r.run(r.saved, "checkout", "-b", "tentativa")
				r.run(r.saved, "commit", "--allow-empty", "-m", "só aqui")
			},
			func(*savedRepo) {}, "o branch tentativa do workspace salvo tem commits",
		},
		"commit não enviado no branch de destino": {
			func(r *savedRepo) {
				r.run(r.saved, "commit", "--allow-empty", "-m", "só aqui")
				r.run(r.saved, "checkout", "-b", "outro", "origin/main")
			},
			func(*savedRepo) {}, "o branch main do workspace salvo tem commits",
		},
		"outro repositório": {
			func(r *savedRepo) { r.run(r.saved, "remote", "set-url", "origin", r.bare+"-outro") },
			func(*savedRepo) {}, "não é deste repositório",
		},
		"sem repositório": {
			func(r *savedRepo) { _ = os.RemoveAll(filepath.Join(r.saved, ".git")) },
			func(*savedRepo) {}, "não é um repositório",
		},
		"remoto fora": {
			func(r *savedRepo) { _ = os.Rename(r.bare, r.bare+"-foi") },
			func(*savedRepo) {}, "buscando o código novo",
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel() // quase todo o tempo é do git
			r := newSavedRepo(t)
			c.local(r)
			c.remote(r)
			before, _ := r.git(context.Background(), r.saved, nil, "rev-parse", "HEAD")
			got, err := r.update("")
			if err == nil || !strings.Contains(err.Error(), c.want) || got.Done {
				t.Fatalf("%+v %v", got, err)
			}
			if after, _ := r.git(context.Background(), r.saved, nil, "rev-parse", "HEAD"); after != before {
				t.Fatal("o commit não muda")
			}
			for _, file := range []string{"README.md", "novo.txt", "config.local"} {
				if r.read(file) == "deles" {
					t.Fatalf("%s foi trocado", file)
				}
			}
		})
	}
}

func TestResultadoContaAAtualizacaoDoWorkspace(t *testing.T) {
	trial := newTrial(t, "echo ok")
	trial.Saved = &SavedUpdate{Done: true, Note: savedNote("dev", "main", strings.Repeat("?? arquivo\n", 24)+"?? fim")}
	trial.Run(context.Background(), nil)
	got := trialResult(t, trial)
	if !got.Passed || !got.Updated || !strings.HasPrefix(got.Output, "O workspace salvo estava em dev") || !strings.Contains(got.Output, "mantidos: 25") || !strings.Contains(got.Output, "… e mais 5.") || !strings.HasSuffix(got.Output, "ok\n") {
		t.Fatalf("%+v", got)
	}
	common := newTrial(t, "true")
	common.Run(context.Background(), nil)
	if got := trialResult(t, common); got.Updated || len(got.Output) > protocol.MaxTrialOutput {
		t.Fatalf("sem atualização, não a diz: %+v", got)
	}
}

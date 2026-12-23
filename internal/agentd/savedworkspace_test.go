package agentd

import (
	"context"
	"fmt"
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
		"token no endereço da remota": {
			func(r *savedRepo) {
				r.run(r.saved, "remote", "set-url", "origin", "https://ana:segredo@git.example.com/acme/api.git")
			},
			func(*savedRepo) {}, "tem uma credencial no endereço da remota",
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
	dir := trial.Workspace.Dir
	r := &savedRepo{t: t, git: isolatedGit(t)}
	r.run(dir, "init")
	for i := range 25 {
		r.write(dir, fmt.Sprintf("arquivo-%02d", i), "")
	}
	trial.Saved = &SavedUpdate{Done: true, Note: "O workspace salvo estava em dev e passou para main.\n"}
	trial.Run(context.Background(), nil)
	got := trialResult(t, trial)
	if !got.Passed || !got.Updated || !strings.HasPrefix(got.Output, "O workspace salvo estava em dev") || !strings.Contains(got.Output, "não estão no git, e ficam: 25") || !strings.Contains(got.Output, "… e mais 5.") || !strings.HasSuffix(got.Output, "ok\n") {
		t.Fatalf("%+v", got)
	}
	common := newTrial(t, "true")
	common.Run(context.Background(), nil)
	if got := trialResult(t, common); got.Updated || len(got.Output) > protocol.MaxTrialOutput {
		t.Fatalf("sem atualização, não a diz: %+v", got)
	}
}

// Uma preparação que muda um arquivo do git não pode parar as sandboxes seguintes: a
// atualização, o teste comum e a sandbox nova seguem a mesma regra.
func TestDepoisDeAtualizarAsSandboxesSeguemRecebendoOCodigo(t *testing.T) {
	t.Parallel()
	r := newSavedRepo(t)
	r.push("lock.json", "um")
	r.push("README.md", "dois\n")
	saved := SavedUpdate{}
	open := func(sandbox string, trial bool, update *SavedUpdate) error {
		return Bootstrap{
			Workdir: r.saved, SandboxID: sandbox, RepoURL: r.bare, Trial: trial, Saved: update, Git: r.git,
			ContextPath: filepath.Join(t.TempDir(), "x"), Setup: "echo mudado > lock.json", SetupLog: filepath.Join(t.TempDir(), "setup.log"),
		}.Prepare(context.Background())
	}
	if err := open("sbx-teste", true, &saved); err != nil || !saved.Done {
		t.Fatal(saved, err)
	}
	trial := newTrial(t, "true")
	trial.Workspace.Dir, trial.Saved = r.saved, &saved
	trial.Run(context.Background(), nil)
	if got := trialResult(t, trial); !got.Passed || !strings.Contains(got.Output, "lock.json") {
		t.Fatalf("a saída conta o que a preparação mudou: %+v", got)
	}
	r.push("README.md", "três\n")
	if err := open("sbx-teste-comum", true, nil); err != nil || r.read("README.md") != "três\n" {
		t.Fatalf("o teste comum: %q %v", r.read("README.md"), err)
	}
	r.push("README.md", "quatro\n")
	if err := open("sbx-nova", false, nil); err != nil || r.read("README.md") != "quatro\n" || r.read("lock.json") != "mudado\n" {
		t.Fatalf("a sandbox nova: %q %v", r.read("README.md"), err)
	}
	r.push("lock.json", "do remoto")
	if err := open("sbx-outra", false, nil); err == nil || !strings.Contains(err.Error(), "lock.json") || r.read("lock.json") != "mudado\n" {
		t.Fatalf("só o conflito de verdade para, e diz o arquivo: %v", err)
	}
}

// O remoto que anda durante a atualização não pode passar por cima de um arquivo ignorado.
func TestWorkspaceSalvoNaoAvancaDepoisDeAtualizado(t *testing.T) {
	t.Parallel()
	r := newSavedRepo(t)
	r.write(r.saved, "config.local", "meu")
	real, raced := r.git, false
	git := func(ctx context.Context, dir string, env []string, args ...string) (string, error) {
		out, err := real(ctx, dir, env, args...)
		if args[0] == "checkout" && !raced {
			raced = true
			r.push("config.local", "deles")
		}
		return out, err
	}
	saved := SavedUpdate{}
	err := Bootstrap{Workdir: r.saved, SandboxID: "sbx-teste", RepoURL: r.bare, Trial: true, Saved: &saved, Git: git, ContextPath: filepath.Join(t.TempDir(), "x")}.Prepare(context.Background())
	if err != nil || !raced || r.read("config.local") != "meu" {
		t.Fatalf("%v %q", err, r.read("config.local"))
	}
}

func TestWorkspaceSalvoConfereOsSubmodulos(t *testing.T) {
	allow := []string{"-c", "protocol.file.allow=always"}
	git := func(r *savedRepo, dir string, args ...string) string {
		return r.run(dir, append(append([]string{}, allow...), args...)...)
	}
	commit := func(r *savedRepo, dir string) {
		r.identify(dir)
		r.run(dir, "commit", "--allow-empty", "-m", "só aqui")
	}
	for name, c := range map[string]struct {
		local func(r *savedRepo)
		want  string
	}{
		"em dia":                          {func(*savedRepo) {}, ""},
		"não iniciado":                    {func(r *savedRepo) { r.run(r.saved, "submodule", "deinit", "-f", "lib") }, ""},
		"commit não enviado":              {func(r *savedRepo) { commit(r, filepath.Join(r.saved, "lib")) }, "o submódulo lib do workspace salvo tem commits"},
		"commit não enviado no de dentro": {func(r *savedRepo) { commit(r, filepath.Join(r.saved, "lib/base")) }, "o submódulo lib/base do workspace salvo tem commits"},
		"hooks e configuração hostis": {func(r *savedRepo) {
			lib := filepath.Join(r.saved, "lib")
			commit(r, lib)
			r.write(r.saved, "mal.sh", "#!/bin/sh\ntouch "+filepath.Join(r.saved, "rodou")+"\n")
			_ = os.Chmod(filepath.Join(r.saved, "mal.sh"), 0o755)
			r.run(lib, "config", "core.fsmonitor", filepath.Join(r.saved, "mal.sh"))
			r.run(lib, "config", "core.sshCommand", filepath.Join(r.saved, "mal.sh"))
			r.run(lib, "config", "remote.origin.url", "ssh://x.example.com/y")
			r.run(lib, "config", "remote.origin.promisor", "true")
		}, "o submódulo lib do workspace salvo tem commits"},
		"repositório ilegível": {func(r *savedRepo) {
			_ = os.WriteFile(filepath.Join(r.saved, "lib", ".git"), []byte("gitdir: /nao/existe"), 0o600)
		}, "não dá para conferir o submódulo lib"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := newSavedRepo(t)
			module := func(inner string) string {
				dir := t.TempDir()
				git(r, dir, "init", "-b", "main")
				commit(r, dir)
				if inner != "" {
					git(r, dir, "submodule", "add", inner, "base")
					r.run(dir, "commit", "-m", "base")
				}
				return dir
			}
			git(r, r.other, "submodule", "add", module(module("")), "lib")
			r.push("README.md", "com lib\n")
			if _, err := r.update(""); err != nil {
				t.Fatal(err)
			}
			git(r, r.saved, "submodule", "update", "--init", "--recursive")
			r.push("README.md", "depois\n")
			c.local(r)
			head := func() string {
				out, _ := r.git(context.Background(), filepath.Join(r.saved, "lib"), nil, "rev-parse", "HEAD")
				return out
			}
			before := head()
			_, err := r.update("")
			if c.want == "" && (err != nil || r.read("README.md") != "depois\n") || c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want) || r.read("README.md") == "depois\n") {
				t.Fatalf("%v", err)
			}
			if name != "não iniciado" && head() != before {
				t.Error("a plataforma não move o submódulo")
			}
			if _, err := os.Stat(filepath.Join(r.saved, "rodou")); err == nil {
				t.Error("conferir não pode rodar nada do submódulo")
			}
		})
	}
}

package agentd

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// O editor mostra a primeira linha do erro que não reconhece: ela precisa ser o motivo.
func TestPushRecusadoDizOMotivoNaPrimeiraLinha(t *testing.T) {
	const failed = "error: failed to push some refs to 'https://relay/x.git'\n"
	for name, c := range map[string]struct{ said, first string }{
		"pela plataforma": {
			"To https://relay/x.git\n ! [remote rejected] main -> main (o time não deixa publicar direto em main; envie para outro branch)\n" + failed,
			"push recusado: o time não deixa publicar direto em main; envie para outro branch",
		},
		"pelo servidor de código, que explica à parte": {
			"remote: GitLab: You are not allowed to push code to protected branches on this project.        \nTo x\n ! [remote rejected] a -> a (pre-receive hook declined)\n ! [remote rejected] b -> b (pre-receive hook declined)\n" + failed,
			"push recusado: pre-receive hook declined; GitLab: You are not allowed to push code to protected branches on this project.",
		},
	} {
		got := explainPush(c.said)
		if first, rest, _ := strings.Cut(got, "\n"); first != c.first || strings.Contains(got, "failed to push") || !strings.Contains(rest, "remote rejected") {
			t.Errorf("%s:\n%s", name, got)
		}
	}
	// Atrasado em relação ao servidor, o conselho do editor de atualizar antes está certo.
	for _, said := range []string{" ! [rejected]        main -> main (non-fast-forward)\n" + failed, "remote: a sandbox está suspensa\nfatal: unable to access\n", ""} {
		if got := explainPush(said); got != said {
			t.Errorf("mudou %q para %q", said, got)
		}
	}
	long := explainPush(" ! [remote rejected] a -> a (" + strings.Repeat("é", 5000) + ")\n")
	if first, _, _ := strings.Cut(long, "\n"); len([]rune(first)) > maxPushReason+20 || !strings.HasSuffix(first, "é…") {
		t.Errorf("o aviso não coube: %d", len(first))
	}
}

func TestPushDoEditorSaiComoOGit(t *testing.T) {
	git := isolatedGit(t)
	origin := originRepo(t, git)
	hook := filepath.Join(origin, "hooks", "pre-receive")
	work := filepath.Join(t.TempDir(), "w")
	if _, err := git(t.Context(), ".", nil, "clone", "-q", origin, work); err != nil {
		t.Fatal(err)
	}
	path, _ := exec.LookPath("git")
	push := func(branch string) (int, string) {
		var out, errOut strings.Builder
		code := RunEditorPush([]string{path, "-C", work, "push", "origin", "HEAD:" + branch}, nil, &out, &errOut)
		return code, errOut.String()
	}
	if code, said := push("ana/x"); code != 0 || !strings.Contains(said, "ana/x") {
		t.Errorf("%d %s", code, said)
	}
	if err := os.MkdirAll(filepath.Dir(hook), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(hook, []byte("#!/bin/sh\necho 'aqui não' >&2\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if code, said := push("ana/y"); code != 1 || !strings.HasPrefix(said, "push recusado: pre-receive hook declined; aqui não\n") {
		t.Errorf("%d %s", code, said)
	}
	// Com algo na saída, a extensão mostraria a última linha do erro.
	local := filepath.Join(work, ".git", "hooks", "pre-push")
	hookSays := func(exit string) {
		if err := os.WriteFile(local, []byte("#!/bin/sh\necho 'faltou rodar os testes'\nexit "+exit+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for exit, first := range map[string]string{"0": "push recusado: pre-receive hook declined; aqui não\n", "1": "faltou rodar os testes\n"} {
		hookSays(exit)
		var out, errOut strings.Builder
		code := RunEditorPush([]string{path, "-C", work, "push", "origin", "HEAD:ana/z"}, nil, &out, &errOut)
		if code != 1 || out.Len() > 0 || !strings.HasPrefix(errOut.String(), first) || strings.Contains(errOut.String(), "failed to push") {
			t.Errorf("hook que sai com %s: %d %q %s", exit, code, out.String(), errOut.String())
		}
	}
	var errOut strings.Builder
	if code := RunEditorPush([]string{filepath.Join(work, "nada")}, nil, &errOut, &errOut); code != 1 || errOut.Len() == 0 {
		t.Errorf("sem o git: %d %s", code, errOut.String())
	}
	if code := RunEditorPush(nil, nil, &errOut, &errOut); code != 2 {
		t.Errorf("sem comando: %d", code)
	}
}

// O branch com commits dos dois lados, num repositório que manda buscar submódulos que o editor
// não alcança.
func TestPullDoEditorJuntaOsDoisLados(t *testing.T) {
	quietToolchain(t)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	root := t.TempDir()
	home := filepath.Join(root, "home")
	e := WebEditor{Dir: editorImage(t, ""), Workdir: filepath.Join(root, "w"), Home: home, GitName: "Ana", GitEmail: "ana@example.com", GitHost: "gitlab.example.com", RepoURL: "https://gitlab.example.com/acme/api.git", Log: discardLog,
		relayURL: "wss://relay.example.com", credential: "!false"}
	run := func(dir, name string, args ...string) (string, error) {
		cmd := exec.CommandContext(t.Context(), name, args...)
		cmd.Dir, cmd.Env = dir, append(e.env(), "GIT_ALLOW_PROTOCOL=file")
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	must := func(dir string, args ...string) string {
		t.Helper()
		out, err := run(dir, "git", append([]string{"-c", "user.name=Bia", "-c", "user.email=bia@example.com"}, args...)...)
		if err != nil {
			t.Fatalf("%v: %s", args, out)
		}
		return out
	}
	commit := func(dir, file, text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, file), []byte(text+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		must(dir, "add", file)
		must(dir, "commit", "-q", "-m", "muda "+file)
	}
	lib, origin := filepath.Join(root, "lib"), filepath.Join(root, "o")
	must(root, "init", "-q", "-b", "main", lib)
	commit(lib, "a", "1")
	must(root, "init", "-q", "-b", "main", origin)
	must(origin, "submodule", "--quiet", "add", lib, "lib")
	commit(origin, "base", "1")
	must(root, "clone", "-q", "--recurse-submodules", origin, e.Workdir)
	must(e.Workdir, "config", "submodule.recurse", "true")
	if err := e.Prepare(t.Context()); err != nil {
		t.Fatal(err)
	}
	// O submódulo anda no servidor e deixa de ser alcançável.
	commit(lib, "a", "2")
	must(filepath.Join(origin, "lib"), "pull", "-q")
	must(origin, "add", "lib")
	commit(origin, "da-bia", "1")
	commit(e.Workdir, "da-ana", "1")
	if err := os.Rename(lib, lib+"-fora"); err != nil {
		t.Fatal(err)
	}
	git := filepath.Join(home, "bin", "git")
	if out, err := run(e.Workdir, git, "pull", "--tags"); err != nil {
		t.Fatalf("atualizar: %s", out)
	}
	for _, file := range []string{"da-ana", "da-bia"} {
		if _, err := os.Stat(filepath.Join(e.Workdir, file)); err != nil {
			t.Error(err)
		}
	}
	if parents := strings.Fields(must(e.Workdir, "log", "-1", "--format=%P")); len(parents) != 2 {
		t.Errorf("não foi um merge: %v", parents)
	}

	commit(origin, "base", "da Bia")
	commit(e.Workdir, "base", "da Ana")
	out, err := run(e.Workdir, git, "pull", "--tags")
	if err == nil || !strings.Contains(out, "CONFLICT (content)") {
		t.Errorf("conflito: %v %s", err, out)
	}
	if state := must(e.Workdir, "status", "--porcelain", "base"); !strings.HasPrefix(state, "UU ") {
		t.Errorf("o conflito não ficou à vista: %q", state)
	}
}

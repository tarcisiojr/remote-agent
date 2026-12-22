package agentd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"remote-agents/internal/protocol"
)

// TestMain deixa o binário de teste fazer o papel do agentd chamado como git.
func TestMain(m *testing.M) {
	if filepath.Base(os.Args[0]) == GitCommandName {
		fmt.Fprintln(os.Stderr, "git:", RunGit(os.Args[1:]))
		os.Exit(127)
	}
	if len(os.Args) == 3 && os.Args[1] == EditorCommandName {
		os.Exit(RunEditor(os.Args[2]))
	}
	os.Exit(m.Run())
}

var autonomous = []string{"Agent: Claude Code", "Agent-Mode: autonomous", "Agent-Task: tsk-1", "Authorized-By: Ana Conceição"}

// sandboxGit é um repositório visto de duas formas: pela sessão do agente e por
// um shell aberto na sandbox.
type sandboxGit struct {
	t       *testing.T
	dir     string
	session []string // ambiente da sessão do agente
	shell   []string
	marks   GitMarks
}

func newSandboxGit(t *testing.T) *sandboxGit {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	marks := GitMarks{Bin: filepath.Join(t.TempDir(), "bin"), Dir: filepath.Join(t.TempDir(), "autoria"), Log: slog.New(slog.DiscardHandler)}
	for range 2 { // a segunda partida refaz o git das sessões
		if err := marks.Install(self); err != nil {
			t.Fatal(err)
		}
	}
	env := append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+filepath.Join(t.TempDir(), "gitconfig"), "GIT_TERMINAL_PROMPT=0", "EDITOR=true", "GIT_EDITOR=true")
	g := &sandboxGit{t: t, dir: t.TempDir(), marks: marks, shell: env}
	g.session = append(append(slices.Clone(env), marks.Prepare(t.Context(), "s1")...), protocol.SessionEnv+"=s1", "PATH="+marks.Bin+":"+os.Getenv("PATH"))
	if err := marks.Set("s1", autonomous); err != nil {
		t.Fatal(err)
	}
	g.person("init", "-q", "-b", "main")
	g.person("config", "--global", "user.name", "Ana")
	g.person("config", "--global", "user.email", "ana@example.com")
	return g
}

func (g *sandboxGit) run(env []string, stdin string, args ...string) (string, error) {
	cmd := exec.Command("sh", append([]string{"-c", `exec git "$@"`, "git"}, args...)...)
	cmd.Dir, cmd.Env, cmd.Stdin = g.dir, env, strings.NewReader(stdin)
	out, err := cmd.CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

func (g *sandboxGit) must(env []string, stdin string, args ...string) string {
	g.t.Helper()
	out, err := g.run(env, stdin, args...)
	if err != nil {
		g.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return out
}

func (g *sandboxGit) agent(args ...string) string {
	g.t.Helper()
	return g.must(g.session, "", args...)
}
func (g *sandboxGit) person(args ...string) string {
	g.t.Helper()
	return g.must(g.shell, "", args...)
}

var changes atomic.Int64

// change muda um arquivo e o põe no índice.
func (g *sandboxGit) change(name string) {
	g.t.Helper()
	if err := os.WriteFile(filepath.Join(g.dir, name), []byte(strings.Repeat("x", int(changes.Add(1)))+"\n"), 0o600); err != nil {
		g.t.Fatal(err)
	}
	g.person("add", "-A")
}

func (g *sandboxGit) message(rev string) string { return g.person("log", "-1", "--format=%B", rev) }

func (g *sandboxGit) wantMarked(what, subject string) {
	g.t.Helper()
	got := g.message("HEAD")
	want := subject + "\n\n" + strings.Join(autonomous, "\n")
	if got != want {
		g.t.Errorf("%s:\n%s\n--- esperado\n%s", what, got, want)
	}
}

func TestCommitDoAgenteTemAMarca(t *testing.T) {
	g := newSandboxGit(t)
	g.person("config", "alias.ci", "commit -v")
	g.person("config", "alias.grava", "-c core.abbrev=9 ci")
	other := t.TempDir()
	file := filepath.Join(t.TempDir(), "mensagem")
	_ = os.WriteFile(file, []byte("feat: arquivo\n"), 0o600)
	for _, tt := range []struct {
		name, subject, stdin string
		dir                  string
		args                 []string
	}{
		{name: "simples", subject: "feat: a", args: []string{"commit", "-m", "feat: a"}},
		{name: "de outra pasta", subject: "feat: b", dir: other, args: []string{"-C", g.dir, "commit", "-qam", "feat: b"}},
		{name: "opções antes", subject: "feat: c", args: []string{"--no-pager", "-c", "core.abbrev=8", "--git-dir", ".git", "commit", "-m", "feat: c"}},
		{name: "entrada padrão", subject: "feat: d", stdin: "feat: d\n", args: []string{"commit", "-F", "-"}},
		{name: "arquivo", subject: "feat: arquivo", args: []string{"commit", "--file=" + file}},
		{name: "apelido", subject: "feat: e", args: []string{"ci", "-m", "feat: e"}},
		{name: "apelido de apelido", subject: "feat: f", args: []string{"grava", "-m", "feat: f"}},
		{name: "com caminho", subject: "feat: g", args: []string{"commit", "-m", "feat: g", "--", "arquivo"}},
	} {
		g.change("arquivo")
		dir := g.dir
		if tt.dir != "" {
			g.dir = tt.dir
		}
		g.must(g.session, tt.stdin, tt.args...)
		g.dir = dir
		g.wantMarked(tt.name, tt.subject)
	}
	if author := g.person("log", "-1", "--format=%an <%ae>|%cn"); author != "Ana <ana@example.com>|Ana" {
		t.Errorf("o autor continua sendo a pessoa: %s", author)
	}
}

func TestCommitForaDaSessaoNaoTemAMarca(t *testing.T) {
	g := newSandboxGit(t)
	g.change("a")
	g.person("commit", "-m", "feat: da pessoa")
	if got := g.message("HEAD"); got != "feat: da pessoa" {
		t.Errorf("shell da pessoa: %q", got)
	}
	// O WIP é salvo pelo agentd, com o git de verdade.
	g.person("config", "user.useConfigOnly", "true")
	remote := t.TempDir()
	g.person("init", "-q", "--bare", remote)
	g.person("remote", "add", "origin", remote)
	g.change("b")
	saved, err := SaveWIP(context.Background(), func(_ context.Context, _ string, env []string, args ...string) (string, error) {
		return g.run(append(slices.Clone(g.shell), env...), "", args...)
	}, g.dir, "sbx-1")
	if err != nil || !saved {
		t.Fatal(saved, err)
	}
	if got := g.person("--git-dir", remote, "log", "-1", "--format=%B", WIPBranch("sbx-1")); strings.Contains(got, "Agent") {
		t.Errorf("WIP com marca: %q", got)
	}
}

func TestMarcaNaoSeRepete(t *testing.T) {
	g := newSandboxGit(t)
	g.change("a")
	g.agent("commit", "-m", "feat: a")
	g.agent("commit", "--amend", "--no-edit")
	g.wantMarked("amend sem editar", "feat: a")
	g.agent("commit", "--amend", "-m", "feat: a\n\nCorpo.\n\nCo-Authored-By: Bot <bot@example.com>")
	got := g.message("HEAD")
	if want := "feat: a\n\nCorpo.\n\nCo-Authored-By: Bot <bot@example.com>\n" + strings.Join(autonomous, "\n"); got != want {
		t.Errorf("com a linha que o cliente já põe:\n%s", got)
	}
	g.change("a")
	g.agent("commit", "--fixup", "HEAD")
	g.change("a")
	g.agent("commit", "--squash", "HEAD~1", "-m", "mais")
	g.agent("-c", "sequence.editor=true", "rebase", "-q", "-i", "--autosquash", "--root")
	got = g.message("HEAD")
	if g.person("rev-list", "--count", "HEAD") != "1" || !strings.HasSuffix(got, strings.Join(autonomous, "\n")) {
		t.Errorf("depois do rebase:\n%s", got)
	}
}

func TestMergeRebaseECherryPickSeguem(t *testing.T) {
	g := newSandboxGit(t)
	g.change("base")
	g.person("commit", "-m", "base")
	g.agent("switch", "-qc", "trabalho")
	g.change("t")
	g.agent("commit", "-m", "feat: t")
	g.agent("switch", "-q", "main")
	g.change("m")
	g.person("commit", "-m", "feat: m")
	g.agent("cherry-pick", "trabalho")
	g.wantMarked("cherry-pick", "feat: t")
	g.agent("reset", "-q", "--hard", "HEAD~1")
	g.agent("merge", "--no-edit", "trabalho")
	if parents := g.person("log", "-1", "--format=%P"); len(strings.Fields(parents)) != 2 {
		t.Errorf("merge: %s", parents)
	}
	g.agent("reset", "-q", "--hard", "HEAD~1")
	g.agent("rebase", "-q", "trabalho")
	if got := g.message("HEAD"); got != "feat: m" {
		t.Errorf("o rebase não marca o commit da pessoa: %q", got)
	}
}

// Os ganchos do repositório continuam valendo, onde quer que ele os ponha.
func TestGanchosDoRepositorioRodam(t *testing.T) {
	for _, hooks := range []string{".git/hooks", ".husky"} {
		g := newSandboxGit(t)
		if hooks != ".git/hooks" {
			g.person("config", "core.hooksPath", hooks)
		}
		dir := filepath.Join(g.dir, hooks)
		_ = os.MkdirAll(dir, 0o700)
		write := func(name, script string) {
			if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"+script), 0o700); err != nil {
				t.Fatal(err)
			}
		}
		write("pre-commit", "touch .git/pre\n")
		write("commit-msg", `grep -q '^Agent: Claude Code$' "$1" && grep -q '^feat' "$1" || { echo recusado; exit 1; }`+"\n")
		g.change("a")
		g.agent("commit", "-m", "feat: a")
		if _, err := os.Stat(filepath.Join(g.dir, ".git/pre")); err != nil {
			t.Errorf("%s: pre-commit não rodou", hooks)
		}
		g.change("a")
		if out, err := g.run(g.session, "", "commit", "-m", "ruim"); exitCode(err) != 1 || !strings.Contains(out, "recusado") {
			t.Errorf("%s: o gancho deveria recusar: %v %s", hooks, err, out)
		}
		if got := g.message("HEAD"); !strings.HasPrefix(got, "feat: a") {
			t.Errorf("%s: %q", hooks, got)
		}
	}
}

func exitCode(err error) int {
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return exit.ExitCode()
	}
	return -1
}

func TestGitDaSessaoSeComportaComoOGit(t *testing.T) {
	g := newSandboxGit(t)
	remote := t.TempDir()
	g.person("init", "-q", "--bare", remote)
	g.person("remote", "add", "origin", remote)
	g.change("a")
	g.agent("commit", "-m", "feat: a")
	g.agent("push", "-q", "origin", "main")
	if g.person("--git-dir", remote, "rev-parse", "main") != g.person("rev-parse", "HEAD") {
		t.Error("o push não chegou")
	}
	for _, args := range [][]string{{"inexistente"}, {"rev-parse", "--verify", "nada"}, {"commit", "-m", "vazio"}, {}, {"-C"}} {
		mine, mineErr := g.run(g.session, "", args...)
		real, realErr := g.run(g.shell, "", args...)
		if exitCode(mineErr) != exitCode(realErr) || mine != real {
			t.Errorf("git %v: %v %q, o de verdade: %v %q", args, mineErr, mine, realErr, real)
		}
	}
}

func TestQualMarcaValeNaSessao(t *testing.T) {
	g := newSandboxGit(t)
	commit := func(env ...string) string {
		t.Helper()
		g.change("a")
		g.must(append(slices.Clone(g.session), env...), "", "commit", "-m", "x")
		return strings.TrimPrefix(strings.TrimPrefix(g.message("HEAD"), "x"), "\n\n")
	}
	_ = os.Remove(markFile(g.marks.Dir, originMark)) // a plataforma ainda não abriu nenhuma
	own := GitTrailersEnv + `=["Agent: Aberta pelo agentd"]`
	if got := commit(own, protocol.SessionEnv+"=continua"); got != "Agent: Aberta pelo agentd" {
		t.Errorf("sessão sem registro: %q", got)
	}
	if err := g.marks.Set("s2", nil); err != nil {
		t.Fatal(err)
	}
	if got := commit(own, protocol.SessionEnv+"=s2"); got != "" {
		t.Errorf("a política desligou a marca: %q", got)
	}
	for name, content := range map[string]string{"ilegível": "{", "de duas linhas": `["Agent: a\nb: c"]`} {
		_ = os.WriteFile(filepath.Join(g.marks.Dir, "s1.json"), []byte(content), 0o600)
		if got := commit(); got != "" {
			t.Errorf("arquivo %s: %q", name, got)
		}
	}
	if got := commit(protocol.SessionEnv + "=../../x"); got != "" {
		t.Errorf("sessão inválida: %q", got)
	}
}

func TestMarkCommitNaoMexeNoResto(t *testing.T) {
	aliases := map[string]string{"alias.sh": "!git commit", "alias.a": "b", "alias.b": "a", "alias.st": "status -sb", "alias.vazio": "-v"}
	version := "git version 2.39.5"
	git := func(args ...string) string {
		if args[0] == "version" {
			return version
		}
		return aliases[args[len(args)-1]]
	}
	for _, args := range [][]string{
		nil, {"--version"}, {"status"}, {"st"}, {"sh", "-m", "a"}, {"a"}, {"vazio"}, {"commit", "--help"}, {"commit-tree", "x"}, {"log", "commit"},
	} {
		if got, env := markCommit(args, autonomous, git); !slices.Equal(got, args) || env != nil {
			t.Errorf("%v virou %v", args, got)
		}
	}
	for v, marked := range map[string]bool{"git version 2.31.1": false, "git version 2.32.0": true, "git version 3.0": true, "git version 1.99": false, "": false} {
		version = v
		if got, _ := markCommit([]string{"commit", "-m", "x"}, autonomous, git); (len(got) > 3) != marked {
			t.Errorf("%q: %v", v, got)
		}
	}
}

func TestInstalarOGitDasSessoes(t *testing.T) {
	file := filepath.Join(t.TempDir(), "arquivo")
	_ = os.WriteFile(file, nil, 0o600)
	if err := (GitMarks{Bin: file, Dir: t.TempDir()}).Install("/agentd"); err == nil {
		t.Error("Bin é um arquivo")
	}
	bin := t.TempDir()
	_ = os.MkdirAll(filepath.Join(bin, "git", "x"), 0o700)
	if err := (GitMarks{Bin: bin, Dir: t.TempDir()}).Install("/agentd"); err == nil {
		t.Error("não dá para trocar uma pasta cheia")
	}
	if err := (GitMarks{Dir: file}).Set("s1", nil); err == nil {
		t.Error("Dir é um arquivo")
	}
	t.Setenv("PATH", t.TempDir())
	if err := RunGit(nil); err == nil || !strings.Contains(err.Error(), "não encontrado") {
		t.Errorf("sem git no PATH: %v", err)
	}
}

// A marca vem com o pedido da sessão e está pronta antes de ela abrir.
func TestSessaoCriadaGuardaAMarca(t *testing.T) {
	srv, ts := startRelay(t)
	fake, tmux := newFakeTmux()
	marks := GitMarks{Bin: "/b", Dir: t.TempDir(), Log: slog.New(slog.DiscardHandler)}
	tmux.InitCommand, tmux.Prepare = "claude", marks.Prepare
	var ready atomic.Value
	run := tmux.Run
	tmux.Run = func(ctx context.Context, args ...string) ([]byte, error) {
		if slices.Contains(args, "new-session") {
			data, _ := os.ReadFile(markFile(marks.Dir, args[slices.Index(args, "-s")+1]))
			ready.Store(string(data))
		}
		return run(ctx, args...)
	}
	startAgentWith(t, srv, testConfig(t, ts), tmux, newFakeSpawner())
	create := func(body string) int {
		resp, err := http.Post(ts.URL+"/v1/sandboxes/sbx-1/sessions", "application/json", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
		return resp.StatusCode
	}
	if status := create(`{"name":"s8","command":"claude","trailers":["a\nb"]}`); status != http.StatusBadRequest {
		t.Fatalf("linha inválida: %d", status)
	}
	for _, name := range []string{"s9", ""} { // sem nome, quem escolhe é o tmux
		if status := create(`{"name":"` + name + `","command":"claude","trailers":["Agent: Claude Code"]}`); status != http.StatusCreated {
			t.Fatal(status)
		}
		if ready.Load() != `["Agent: Claude Code"]` {
			t.Errorf("%q abriu sem a marca pronta: %v", name, ready.Load())
		}
	}
	calls := fake.log()
	for _, want := range []string{"-e " + GitBinEnv + "=/b -e " + GitMarksEnv + "=" + marks.Dir, ` PATH="$` + GitBinEnv + `:$PATH"; claude`} {
		if !strings.Contains(calls, want) {
			t.Errorf("faltou %q em %s", want, calls)
		}
	}
	_ = os.RemoveAll(marks.Dir) // sem onde guardar, a sessão abre do mesmo jeito
	if status := create(`{"name":"s7","command":"claude","trailers":["Agent: Claude Code"]}`); status != http.StatusCreated {
		t.Fatal(status)
	}
}

// Uma sessão sem marca própria tem a da origem da sandbox, nunca a de outra
// sessão que usou o mesmo nome.
func TestMarcaDaOrigem(t *testing.T) {
	g := newSandboxGit(t) // a primeira sessão é a da tarefa
	assisted := []string{"Agent: OpenCode", "Agent-Mode: assisted"}
	marks := func(session string) []string {
		return sessionTrailers(func(name string) string {
			return map[string]string{protocol.SessionEnv: session, GitMarksEnv: g.marks.Dir, GitTrailersEnv: `["Agent: x"]`}[name]
		})
	}
	g.marks.Prepare(WithTrailers(t.Context(), assisted), "s2")
	if got := marks("s2"); !slices.Equal(got, assisted) {
		t.Errorf("com registro: %q", got)
	}
	if got := marks("continua"); !slices.Equal(got, autonomous) {
		t.Errorf("reaberta pelo agentd: %q", got)
	}
	if got := g.marks.Prepare(t.Context(), "s2"); len(got) != 2 || !slices.Equal(marks("s2"), assisted) {
		t.Errorf("retomada, a sessão mantém a dela: %q", marks("s2"))
	}
	// O disco recusa a marca nova: a antiga já não vale.
	_ = os.Mkdir(markFile(g.marks.Dir, "s2")+".tmp", 0o700)
	g.marks.Prepare(WithTrailers(t.Context(), []string{"Agent: Nova"}), "s2")
	if got := marks("s2"); !slices.Equal(got, autonomous) {
		t.Errorf("depois da falha: %q", got)
	}
}

// Numa sessão de verdade, o git do agente é o que marca: o tmux descarta um PATH passado com -e.
func TestTmuxUsaOGitQueMarca(t *testing.T) {
	tmux := realTmux(t)
	bin, out := t.TempDir(), filepath.Join(t.TempDir(), "saida")
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte("#!/bin/sh\necho marca\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	tmux.Prepare = GitMarks{Bin: bin, Dir: "/d"}.Prepare
	tmux.InitCommand = "git commit > " + out + "; cat"
	// O PATH do agente da sessão não pode tirar o git que marca da frente.
	for name, agent := range map[string]*protocol.SessionAgent{"s1": nil, "s2": {ID: "acme-homolog", Base: "claude"}} {
		_ = os.Remove(out)
		if _, err := tmux.Create(context.Background(), name, "", agent); err != nil {
			t.Fatal(err)
		}
		waitFor(t, func() bool { data, _ := os.ReadFile(out); return string(data) == "marca\n" })
	}
}

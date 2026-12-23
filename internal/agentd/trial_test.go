package agentd

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"remote-agents/internal/protocol"
)

func newTrial(t *testing.T, checks ...string) *Trial {
	t.Helper()
	dir := t.TempDir()
	return &Trial{
		Workspace: Workspace{Dir: t.TempDir()}, Checks: checks,
		SetupLog: filepath.Join(dir, "ra", "setup.log"), Log: filepath.Join(dir, "ra", "teste.log"),
	}
}

func trialResult(t *testing.T, trial *Trial) protocol.Trial {
	t.Helper()
	data, err := trial.Answer(context.Background(), protocol.TrialPath)
	if err != nil {
		t.Fatal(err)
	}
	if len(data) > protocol.MaxWorkspaceData {
		t.Fatalf("a resposta tem %d bytes e não cabe no canal", len(data))
	}
	var got protocol.Trial
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	return got
}

func TestTesteRodaOsComandosNaOrdem(t *testing.T) {
	trial := newTrial(t, "echo um > a", "test -f a && echo achei")
	if got := trialResult(t, trial); got.Done {
		t.Fatalf("ainda não rodou: %+v", got)
	}
	trial.Run(context.Background(), nil)
	got := trialResult(t, trial)
	if !got.Done || !got.Passed || got.Step != protocol.TrialChecks || !strings.HasSuffix(got.Output, "achei\n") {
		t.Fatalf("resultado: %+v", got)
	}
}

func TestTesteParaNoPrimeiroErro(t *testing.T) {
	trial := newTrial(t, "true", "echo quebrou >&2; exit 3", "touch nunca")
	trial.Run(context.Background(), nil)
	got := trialResult(t, trial)
	if !got.Done || got.Passed || got.ExitCode != 3 || !strings.HasPrefix(got.Command, "echo quebrou") || !strings.Contains(got.Output, "quebrou\n") {
		t.Fatalf("resultado: %+v", got)
	}
	if _, err := os.Stat(filepath.Join(trial.Workspace.Dir, "nunca")); err == nil {
		t.Fatal("o terceiro comando não deveria rodar")
	}
}

func TestPreparacaoQueFalhaNemComecaOsComandos(t *testing.T) {
	trial := newTrial(t, "touch nunca")
	b := setupBootstrap(t, "echo faltou o pacote; exit 1")
	b.Workdir, b.SetupLog, b.Trial = trial.Workspace.Dir, trial.SetupLog, true
	trial.Run(context.Background(), b.Prepare(context.Background()))
	got := trialResult(t, trial)
	if !got.Done || got.Passed || got.Step != protocol.TrialPrepare || !strings.Contains(got.Error, "preparação falhou") || got.Output != "faltou o pacote\n" {
		t.Fatalf("resultado: %+v", got)
	}
	if _, err := os.Stat(filepath.Join(trial.Workspace.Dir, "nunca")); err == nil {
		t.Fatal("os comandos não deveriam rodar")
	}
	trial.Run(context.Background(), errors.New(strings.Repeat("x", 1<<20)))
	if got := trialResult(t, trial); len(got.Error) != maxTrialError {
		t.Fatalf("motivo com %d bytes", len(got.Error))
	}
}

func TestTesteTemPrazoSomado(t *testing.T) {
	trial := newTrial(t, "sleep 0.05", "sleep 30 & sleep 30")
	trial.Timeout = 3 * time.Second // folga para o primeiro comando numa máquina ocupada
	start := time.Now()
	trial.Run(context.Background(), nil)
	got := trialResult(t, trial)
	if got.Passed || !got.TimedOut || got.ExitCode != -1 || !strings.HasPrefix(got.Command, "sleep 30") {
		t.Fatalf("resultado: %+v", got)
	}
	if took := time.Since(start); took > 10*time.Second {
		t.Fatalf("demorou %s", took)
	}
}

func TestTesteNaoEsperaOQueFicaEmSegundoPlano(t *testing.T) {
	trial := newTrial(t, "sleep 30 &")
	start := time.Now()
	trial.Run(context.Background(), nil)
	if got := trialResult(t, trial); !got.Passed || time.Since(start) > 20*time.Second {
		t.Fatalf("resultado: %+v em %s", got, time.Since(start))
	}
}

func TestTesteGuardaOFimDaSaida(t *testing.T) {
	trial := newTrial(t, `head -c 200000 /dev/zero | tr '\0' '\001'; echo fim; exit 1`)
	trial.Run(context.Background(), nil)
	got := trialResult(t, trial)
	if len(got.Output) != protocol.MaxTrialOutput || !strings.HasSuffix(got.Output, "fim\n") {
		t.Fatalf("saída com %d bytes", len(got.Output))
	}
}

func TestTesteDizOCommit(t *testing.T) {
	git := isolatedGit(t)
	bare := originRepo(t, git)
	trial := newTrial(t)
	b := Bootstrap{Workdir: trial.Workspace.Dir, ContextPath: filepath.Join(t.TempDir(), "x"), RepoURL: bare, Git: git, Trial: true}
	trial.Run(context.Background(), b.Prepare(context.Background()))
	want, err := git(context.Background(), trial.Workspace.Dir, nil, "rev-parse", "HEAD")
	if got := trialResult(t, trial); err != nil || !got.Passed || got.Commit != want {
		t.Fatalf("commit %q, esperava %q (%v)", got.Commit, want, err)
	}
}

func TestTesteSemOndeGravar(t *testing.T) {
	trial := newTrial(t, "true")
	trial.Log = t.TempDir()
	trial.Run(context.Background(), nil)
	if got := trialResult(t, trial); !got.Done || got.Passed || got.Error == "" {
		t.Fatalf("resultado: %+v", got)
	}
}

func TestTesteSoInformaOResultado(t *testing.T) {
	trial := newTrial(t)
	for _, path := range []string{"", "segredo.txt"} {
		if _, err := trial.Answer(context.Background(), path); err == nil {
			t.Errorf("%q deveria ser recusado", path)
		}
	}
}

func TestLeOsComandos(t *testing.T) {
	if got, err := ParseChecks(`["a","b"]`); err != nil || len(got) != 2 {
		t.Fatalf("%v %v", got, err)
	}
	if got, err := ParseChecks(""); err != nil || got != nil {
		t.Fatalf("%v %v", got, err)
	}
	if _, err := ParseChecks("{"); err == nil {
		t.Fatal("deveria recusar")
	}
}

// O workspace salvo num blueprint precisa poder ser atualizado: no teste, o que
// uma sandbox comum mantém calada é uma falha.
func TestTesteRecusaWorkspaceQueNaoAtualiza(t *testing.T) {
	git, ctx := isolatedGit(t), context.Background()
	bare := originRepo(t, git)
	copyOf := func(edit func(dir string)) string {
		dir := t.TempDir()
		b := Bootstrap{Workdir: dir, SandboxID: "sbx-antiga", RepoURL: bare, ContextPath: filepath.Join(t.TempDir(), "x"), Git: git}
		if err := b.Prepare(ctx); err != nil {
			t.Fatal(err)
		}
		edit(dir)
		return dir
	}
	for name, c := range map[string]struct {
		dir, repo, want string
	}{
		"igual":      {copyOf(func(string) {}), bare, ""},
		"outro repo": {copyOf(func(string) {}), bare + "-outro", "não é deste repositório"},
		"sem marca":  {copyOf(func(dir string) { _ = os.Remove(filepath.Join(dir, ".git", "remote-agents-sandbox")) }), bare + "-outro", "não é deste repositório"},
		"token na remota": {copyOf(func(dir string) {
			_, _ = git(ctx, dir, nil, "remote", "set-url", "origin", "https://ana:segredo@git.example.com/acme/api.git")
		}), "https://git.example.com/acme/outro.git", "não é deste repositório"},
		"mudança pendente": {copyOf(func(dir string) {
			_ = os.WriteFile(filepath.Join(dir, "README.md"), []byte("mudou"), 0o600)
			_, _ = git(ctx, dir, nil, "add", "-A")
		}), bare, ""},
	} {
		t.Run(name, func(t *testing.T) {
			b := Bootstrap{Workdir: c.dir, SandboxID: "sbx-teste", RepoURL: c.repo, ContextPath: filepath.Join(t.TempDir(), "x"), Git: git, Trial: true}
			err := b.Prepare(ctx)
			if c.want == "" && err != nil || c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)) {
				t.Fatalf("erro: %v", err)
			}
		})
	}
}

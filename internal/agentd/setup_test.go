package agentd

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func setupBootstrap(t *testing.T, script string) Bootstrap {
	t.Helper()
	dir := t.TempDir()
	return Bootstrap{
		Workdir: t.TempDir(), Context: "Instruções.", ContextPath: filepath.Join(dir, "CLAUDE.md"),
		Setup: script, SetupLog: filepath.Join(dir, "ra", "setup.log"),
		Git: isolatedGit(t), // sem isto, o Prepare grava no ~/.gitconfig de quem roda os testes
	}
}

func read(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestPreparacaoRodaNoWorkspace(t *testing.T) {
	b := setupBootstrap(t, "echo instalando\ntouch pronto")
	if err := b.Prepare(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(b.Workdir, "pronto")); err != nil {
		t.Fatal(err)
	}
	if got := read(t, b.SetupLog); got != "instalando\n" {
		t.Fatalf("log: %q", got)
	}
	if got := read(t, b.ContextPath); got != "Instruções.\n" {
		t.Fatalf("contexto: %q", got)
	}
}

func TestPreparacaoQueFalhaAvisaOAgente(t *testing.T) {
	b := setupBootstrap(t, "echo antes\nfalse | cat\ntouch nunca")
	if err := b.Prepare(context.Background()); err == nil || !strings.Contains(err.Error(), "preparação falhou") {
		t.Fatalf("erro: %v", err)
	}
	if _, err := os.Stat(filepath.Join(b.Workdir, "nunca")); err == nil {
		t.Fatal("o script deveria parar no primeiro erro")
	}
	if got := read(t, b.ContextPath); !strings.HasPrefix(got, "Instruções.") || !strings.Contains(got, b.SetupLog) {
		t.Fatalf("contexto: %q", got)
	}
}

func TestPreparacaoTemLimiteDeTempo(t *testing.T) {
	// O filho em segundo plano segura a saída aberta: precisa morrer junto.
	b := setupBootstrap(t, "sleep 30 & sleep 30")
	b.SetupTimeout = 100 * time.Millisecond
	start := time.Now()
	if err := b.Prepare(context.Background()); err == nil || !strings.Contains(err.Error(), "interrompida") {
		t.Fatalf("erro: %v", err)
	}
	if took := time.Since(start); took > 10*time.Second {
		t.Fatalf("demorou %s", took)
	}
}

func TestPreparacaoSemOndeGravarOLog(t *testing.T) {
	b := setupBootstrap(t, "true")
	file := filepath.Join(t.TempDir(), "arquivo")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{filepath.Join(file, "setup.log"), t.TempDir()} {
		b.SetupLog = path
		if err := b.Prepare(context.Background()); err == nil {
			t.Errorf("%s: deveria falhar", path)
		}
	}
}

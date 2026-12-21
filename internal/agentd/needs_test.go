package agentd

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeDevcontainer(t *testing.T, dir, name, content string) {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestAvisaQuandoORepositorioPedeMaisRecursos(t *testing.T) {
	workdir := t.TempDir()
	writeDevcontainer(t, workdir, ".devcontainer/devcontainer.json", `{
		// comentário, como o padrão permite
		"dockerComposeFile": "compose.yml",
		"hostRequirements": {"memory": "8gb", "cpus": 4, "storage": "64gb"},
	}`)
	ctxPath := filepath.Join(t.TempDir(), "CLAUDE.md")
	b := Bootstrap{
		Workdir: workdir, Context: "Use pt-BR.", ContextPath: ctxPath, Git: isolatedGit(t),
		Resources: ParseResources(`{"memoryMb":2048,"cpus":2,"diskGb":30,"docker":false}`),
	}
	if err := b.Prepare(context.Background()); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(ctxPath)
	text := string(data)
	for _, want := range []string{"Use pt-BR.\n\n## O repositório pede mais", "8 GB de memória (esta tem 2 GB)", "4 processadores (esta tem 2)", "64 GB de disco (esta tem 30 GB)", "Docker (esta não tem)", "move_to_blueprint"} {
		if !strings.Contains(text, want) {
			t.Errorf("contexto sem %q: %s", want, text)
		}
	}
}

func TestNaoAvisaQuandoASandboxAtende(t *testing.T) {
	cases := map[string]struct {
		files     map[string]string
		resources string
	}{
		"atende": {
			files:     map[string]string{".devcontainer.json": `{"features": {"ghcr.io/devcontainers/features/docker-in-docker:2": {}}, "hostRequirements": {"memory": "1536mb"}}`},
			resources: `{"memoryMb":6144,"cpus":4,"docker":true}`,
		},
		"sem arquivo":        {resources: `{"memoryMb":2048,"cpus":2}`},
		"sem recursos":       {files: map[string]string{".devcontainer.json": `{"hostRequirements": {"memory": "64gb"}}`}},
		"disco desconhecido": {files: map[string]string{".devcontainer.json": `{"hostRequirements": {"storage": "500gb"}}`}, resources: `{"memoryMb":2048,"cpus":2}`},
		"recursos inválidos": {files: map[string]string{".devcontainer.json": `{"hostRequirements": {"memory": "64gb"}}`}, resources: `{`},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			workdir := t.TempDir()
			for file, content := range c.files {
				writeDevcontainer(t, workdir, file, content)
			}
			note, err := Bootstrap{Workdir: workdir, Resources: ParseResources(c.resources)}.repoNeedsNote()
			if err != nil || note != "" {
				t.Fatalf("aviso = %q, %v", note, err)
			}
		})
	}
}

func TestDevcontainerInvalidoViraErroDaPreparacao(t *testing.T) {
	workdir := t.TempDir()
	writeDevcontainer(t, workdir, ".devcontainer/devcontainer.json", `{"hostRequirements": {"memory": "muita"}}`)
	_, err := Bootstrap{Workdir: workdir, Resources: &Resources{MemoryMB: 2048}}.repoNeedsNote()
	if err == nil || !strings.Contains(err.Error(), ".devcontainer/devcontainer.json") {
		t.Fatalf("erro = %v", err)
	}
	if err := os.Chmod(filepath.Join(workdir, ".devcontainer", "devcontainer.json"), 0); err != nil {
		t.Fatal(err)
	}
	if os.Getuid() != 0 {
		if _, err := (Bootstrap{Workdir: workdir, Resources: &Resources{}}).repoNeedsNote(); err == nil || !strings.Contains(err.Error(), "lendo") {
			t.Fatalf("sem permissão: %v", err)
		}
	}
	if got := gigabytes(1536); got != "1.5 GB" {
		t.Fatalf("gigabytes = %q", got)
	}
	if got := JoinNote("", "aviso"); got != "aviso" {
		t.Fatalf("JoinNote = %q", got)
	}
}

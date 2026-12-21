package agentd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"remote-agents/internal/protocol"
)

// gitIn roda o git no diretório, com uma identidade de teste.
func gitIn(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_AUTHOR_NAME=a", "GIT_AUTHOR_EMAIL=a@x",
		"GIT_COMMITTER_NAME=a", "GIT_COMMITTER_EMAIL=a@x")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v %s", args, err, out)
	}
}

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// agentRepo monta um clone com o trabalho de um agente: um commit, um
// arquivo alterado, um renomeado e arquivos novos.
func agentRepo(t *testing.T) (dir, marker string) {
	t.Helper()
	root := t.TempDir()
	upstream, dir := filepath.Join(root, "upstream"), filepath.Join(root, "work")
	gitIn(t, root, "init", "-q", "-b", "main", upstream)
	write(t, filepath.Join(upstream, "README.md"), "título\n")
	write(t, filepath.Join(upstream, "b.txt"), "b\n")
	gitIn(t, upstream, "add", ".")
	gitIn(t, upstream, "commit", "-q", "-m", "início")
	gitIn(t, root, "clone", "-q", upstream, dir)
	gitIn(t, dir, "checkout", "-q", "-b", "feat")
	write(t, filepath.Join(dir, "README.md"), "título\nnova linha\n")
	gitIn(t, dir, "commit", "-q", "-am", "muda o readme")
	gitIn(t, dir, "mv", "b.txt", "c.txt")
	write(t, filepath.Join(dir, "a.go"), "package a\n\nfunc A() {}")
	write(t, filepath.Join(dir, "dado.bin"), "a\x00b")
	if err := os.MkdirAll(filepath.Join(dir, ".remote-agents", "tools"), 0o755); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(dir, ".remote-agents", "tools", "log.jsonl"), "{}")
	if err := os.Symlink("/etc/hostname", filepath.Join(dir, "segredo")); err != nil {
		t.Fatal(err)
	}
	// O agente tenta fazer o agentd rodar um programa dele ao comparar.
	marker = filepath.Join(root, "executou")
	gitIn(t, dir, "config", "diff.external", "touch "+marker)
	gitIn(t, dir, "config", "core.fsmonitor", "touch "+marker)
	return dir, marker
}

func TestMudancasDoWorkspace(t *testing.T) {
	ctx := context.Background()
	dir, marker := agentRepo(t)
	activity := []Activity{{At: time.Unix(1, 0), Kind: ActivityPrompt, Detail: "oi"}}
	w := Workspace{Dir: dir, Activity: func() []Activity { return activity }}
	c, err := w.Summary(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !c.Repo || c.Branch != "feat" || c.Base != "origin/main" || len(c.Commits) != 1 || c.Commits[0].Subject != "muda o readme" ||
		c.Commits[0].At.IsZero() || len(c.Activity) != 1 {
		t.Fatalf("resumo: %+v", c)
	}
	if len(c.Files) != 5 {
		t.Fatalf("a pasta das ferramentas fica de fora: %+v", c.Files)
	}
	files := map[string]FileChange{}
	for _, f := range c.Files {
		files[f.Path] = f
	}
	for path, want := range map[string]FileChange{
		"README.md": {Path: "README.md", Status: FileModified, Added: 1},
		"c.txt":     {Path: "c.txt", OldPath: "b.txt", Status: FileRenamed},
		"a.go":      {Path: "a.go", Status: FileUntracked, Added: 3},
		"dado.bin":  {Path: "dado.bin", Status: FileUntracked, Binary: true},
		"segredo":   {Path: "segredo", Status: FileUntracked, Added: 1},
	} {
		if files[path] != want {
			t.Errorf("%s: %+v, esperado %+v", path, files[path], want)
		}
	}

	for path, want := range map[string]string{
		"README.md": "+nova linha",
		"a.go":      "+++ b/a.go\n@@ -0,0 +1,3 @@\n+package a\n+\n+func A() {}\n",
		"segredo":   "+link para /etc/hostname",
		"c.txt":     "rename to c.txt",
	} {
		d, err := w.Diff(ctx, path)
		if err != nil || !strings.Contains(d.Patch, want) {
			t.Errorf("diff de %s: %v %q", path, err, d.Patch)
		}
	}
	if d, err := w.Diff(ctx, "dado.bin"); err != nil || !d.Binary || d.Patch != "" {
		t.Fatalf("binário: %+v %v", d, err)
	}
	if _, err := w.Diff(ctx, "/etc/passwd"); !errors.Is(err, ErrNotChanged) {
		t.Fatalf("só os arquivos mudados: %v", err)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("o agentd rodou um programa da configuração do repositório")
	}

	data, err := w.Answer(ctx, "")
	if err != nil || !strings.Contains(string(data), `"base":"origin/main"`) {
		t.Fatalf("resposta: %v %s", err, data)
	}
}

func TestDiffGrandeCabeNoCanal(t *testing.T) {
	dir, _ := agentRepo(t)
	// Caracteres de controle viram \u00XX no JSON: o texto cresce seis vezes.
	write(t, filepath.Join(dir, "log.txt"), strings.Repeat("\x01\x02\x03\x04\x05\x06\x07\n", maxCountedFile/8+10))
	data, err := Workspace{Dir: dir}.Answer(context.Background(), "log.txt")
	var d FileDiff
	if err != nil || json.Unmarshal(data, &d) != nil || !d.Truncated || len(data) > protocol.MaxWorkspaceData {
		t.Fatalf("diff grande: %v %d %v", err, len(data), d.Truncated)
	}
}

func TestWorkspaceSemRemotoOuSemRepositorio(t *testing.T) {
	ctx := context.Background()
	plain := t.TempDir()
	write(t, filepath.Join(plain, "x"), "x")
	if c, err := (Workspace{Dir: plain}).Summary(ctx); err != nil || c.Repo || len(c.Files) != 0 || c.Activity == nil {
		t.Fatalf("sem repositório: %+v %v", c, err)
	}

	// Repositório novo, sem commits: tudo é arquivo novo.
	fresh := t.TempDir()
	gitIn(t, fresh, "init", "-q", "-b", "main")
	write(t, filepath.Join(fresh, "x"), "x\n")
	if c, err := (Workspace{Dir: fresh}).Summary(ctx); err != nil || c.Base != "" || len(c.Files) != 1 || c.Files[0].Status != FileUntracked {
		t.Fatalf("sem commits: %+v %v", c, err)
	}

	// Com commits e sem remoto: só o que não foi commitado.
	gitIn(t, fresh, "add", ".")
	gitIn(t, fresh, "commit", "-q", "-m", "x")
	write(t, filepath.Join(fresh, "x"), "y\n")
	if err := os.Remove(filepath.Join(fresh, "x")); err != nil {
		t.Fatal(err)
	}
	c, err := Workspace{Dir: fresh}.Summary(ctx)
	if err != nil || c.Base != "" || len(c.Commits) != 0 || len(c.Files) != 1 || c.Files[0].Status != FileDeleted {
		t.Fatalf("sem remoto: %+v %v", c, err)
	}
	if d, err := (Workspace{Dir: fresh}).Diff(ctx, "x"); err != nil || !strings.Contains(d.Patch, "deleted file") {
		t.Fatalf("diff apagado: %+v %v", d, err)
	}
}

func TestLimiteDeArquivosMudados(t *testing.T) {
	dir := t.TempDir()
	gitIn(t, dir, "init", "-q", "-b", "main")
	for i := range maxChangedFiles + 5 {
		write(t, filepath.Join(dir, fmt.Sprintf("f%03d", i)), "x")
	}
	c, err := Workspace{Dir: dir}.Summary(context.Background())
	if err != nil || !c.Truncated || len(c.Files) != maxChangedFiles {
		t.Fatalf("limite: %d %v %v", len(c.Files), c.Truncated, err)
	}
}

func TestMudancasPeloRelay(t *testing.T) {
	dir, _ := agentRepo(t)
	srv, ts := startRelay(t)
	cfg := testConfig(t, ts)
	cfg.Workspace = Workspace{Dir: dir}.Answer
	startAgentWith(t, srv, cfg, newFakeSessions("s1"), nil)
	get := func(url, query string) (int, string) {
		resp, err := http.Get(url + "/v1/sandboxes/sbx-1/workspace" + query)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(body)
	}
	if status, body := get(ts.URL, ""); status != http.StatusOK || !strings.Contains(body, `"branch":"feat"`) {
		t.Fatalf("resumo: %d %s", status, body)
	}
	if status, body := get(ts.URL, "?path=README.md"); status != http.StatusOK || !strings.Contains(body, "nova linha") {
		t.Fatalf("diff: %d %s", status, body)
	}
	if status, _ := get(ts.URL, "?path=nada"); status != http.StatusNotFound {
		t.Fatalf("arquivo que não mudou: %d", status)
	}
	if status, _ := get(ts.URL, "?path=%01"); status != http.StatusBadRequest {
		t.Fatalf("caminho inválido: %d", status)
	}

	srv2, ts2 := startRelay(t)
	startAgentWith(t, srv2, testConfig(t, ts2), newFakeSessions("s1"), nil)
	if status, _ := get(ts2.URL, ""); status == http.StatusOK {
		t.Fatal("agentd sem workspace recusa")
	}
}

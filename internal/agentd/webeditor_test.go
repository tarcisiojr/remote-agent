package agentd

import (
	"context"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"remote-agents/internal/agenttoken"
)

// editorImage imita a imagem do editor: o servidor é o script que o teste der.
func editorImage(t *testing.T, server string) string {
	t.Helper()
	dir := t.TempDir()
	bin := filepath.Join(dir, "server", "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	for path, data := range map[string]string{
		filepath.Join(bin, "code-server"):      "#!/bin/sh\n" + server,
		filepath.Join(dir, "settings.json"):    `{"files.autoSave":"afterDelay"}`,
		filepath.Join(dir, "keybindings.json"): `[]`,
	} {
		if err := os.WriteFile(path, []byte(data), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func quietToolchain(t *testing.T) {
	t.Helper()
	for name := range toolchainEnv("x", "y") {
		t.Setenv(name, "")
	}
	t.Setenv("PATH", os.Getenv("PATH"))
}

// O editor sai com o nome da pessoa nos commits e sem nada do agentd no ambiente, que o código
// do projeto também lê.
func TestEditorRecebeSoOQuePrecisa(t *testing.T) {
	quietToolchain(t)
	t.Setenv("AGENTD_TOKEN", "segredo")
	work, home := t.TempDir(), t.TempDir()
	out := filepath.Join(home, "visto")
	e := WebEditor{
		Dir: editorImage(t, `{ env; echo "$@"; git config user.name; git config user.email; } > "`+out+`"`), Workdir: work, Home: home, Port: 13337,
		GitName: "Ana", GitEmail: "ana@example.com", Log: discardLog,
	}
	if err := e.Prepare(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := e.Run(t.Context()); err == nil || !strings.Contains(err.Error(), "o editor parou") {
		t.Errorf("o que sai sozinho é um erro: %v", err)
	}
	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	seen := string(data)
	for _, want := range []string{"HOME=" + home + "\n", "EXTENSIONS_GALLERY={}\n", "GIT_TERMINAL_PROMPT=0\n", "--bind-addr 127.0.0.1:13337", "--reconnection-grace-time 60", "\nAna\nana@example.com\n"} {
		if !strings.Contains(seen, want) {
			t.Errorf("falta %q em:\n%s", want, seen)
		}
	}
	if strings.Contains(seen, "AGENTD_") {
		t.Errorf("o ambiente do agentd vazou:\n%s", seen)
	}
	settings, _ := os.ReadFile(filepath.Join(home, "editor", "User", "settings.json"))
	if !strings.Contains(string(settings), "afterDelay") || !strings.Contains(string(settings), filepath.Join(home, "maven.xml")) {
		t.Errorf("configuração: %s", settings)
	}
}

func TestEditorSemAImagemNaoAbre(t *testing.T) {
	quietToolchain(t)
	for _, missing := range []string{"settings.json", "keybindings.json"} {
		dir := editorImage(t, "")
		if err := os.Remove(filepath.Join(dir, missing)); err != nil {
			t.Fatal(err)
		}
		if err := (WebEditor{Dir: dir, Workdir: t.TempDir(), Home: t.TempDir(), Log: discardLog}).Prepare(t.Context()); err == nil {
			t.Errorf("sem %s: devia falhar", missing)
		}
	}
	dir := editorImage(t, "")
	_ = os.WriteFile(filepath.Join(dir, "settings.json"), []byte("{"), 0o600)
	if err := (WebEditor{Dir: dir, Workdir: t.TempDir(), Home: t.TempDir(), Log: discardLog}).Prepare(t.Context()); err == nil {
		t.Error("configuração inválida: devia falhar")
	}
	file := filepath.Join(t.TempDir(), "arquivo")
	_ = os.WriteFile(file, nil, 0o600)
	if err := (WebEditor{Dir: dir, Workdir: t.TempDir(), Home: file, Log: discardLog}).Prepare(t.Context()); err == nil {
		t.Error("sem pasta onde gravar: devia falhar")
	}
}

// Pelo Relay só se chega à porta do editor: nem terminal, nem outra porta.
func TestSoAPortaDoEditorEAtendida(t *testing.T) {
	quietToolchain(t)
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("sem python3 para atender a porta")
	}
	srv, ts := startRelay(t)
	token, err := agenttoken.Keys{Current: testKey}.Issue(agenttoken.Editor, "wed-1", time.Hour, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	ln.Close()
	home := t.TempDir()
	e := WebEditor{
		Dir: editorImage(t, "exec python3 -m http.server --bind 127.0.0.1 "+strconv.Itoa(port)+" >/dev/null 2>&1"), Workdir: t.TempDir(), Home: home, Port: port, Log: discardLog,
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() {
		done <- ServeWebEditor(ctx, e, Config{RelayURL: wsBase(ts), SandboxID: "wed-1", Version: "teste", Identity: &Identity{SandboxID: "wed-1", BootToken: token, Log: discardLog}})
	}()
	waitFor(t, func() bool { return srv.Hub().Has("wed-1") })
	get := func(p int) (int, error) {
		client := http.Client{Timeout: 2 * time.Second, Transport: &http.Transport{DisableKeepAlives: true, DialContext: func(context.Context, string, string) (net.Conn, error) {
			conn, _, err := websocket.Dial(t.Context(), wsBase(ts)+"/v1/sandboxes/wed-1/ports/"+strconv.Itoa(p), nil)
			if err != nil {
				return nil, err
			}
			return websocket.NetConn(t.Context(), conn, websocket.MessageBinary), nil
		}}}
		resp, err := client.Get("http://localhost/")
		if err != nil {
			return 0, err
		}
		defer resp.Body.Close()
		_, _ = io.Copy(io.Discard, resp.Body)
		return resp.StatusCode, nil
	}
	waitFor(t, func() bool { status, _ := get(port); return status == http.StatusOK })
	if status, err := get(port + 1); err == nil {
		t.Errorf("outra porta: %d", status)
	}
	cancel()
	if err := <-done; err != nil {
		t.Errorf("encerrar não é um erro: %v", err)
	}
}

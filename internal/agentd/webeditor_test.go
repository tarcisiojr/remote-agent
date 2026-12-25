package agentd

import (
	"context"
	"encoding/pem"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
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
	seen := string(data) // tem o ambiente de quem roda o teste: não se imprime
	for _, want := range []string{"HOME=" + home + "\n", "EXTENSIONS_GALLERY={}\n", "GIT_TERMINAL_PROMPT=0\n", "--bind-addr 127.0.0.1:13337", "--reconnection-grace-time 60", "\nAna\nana@example.com\n"} {
		if !strings.Contains(seen, want) {
			t.Errorf("o editor não recebeu %q", want)
		}
	}
	if strings.Contains(seen, "AGENTD_") {
		t.Error("o ambiente do agentd vazou")
	}
	settings, _ := os.ReadFile(filepath.Join(home, "editor", "User", "settings.json"))
	if !strings.Contains(string(settings), "afterDelay") || !strings.Contains(string(settings), filepath.Join(home, "maven.xml")) {
		t.Errorf("configuração: %s", settings)
	}
	// Sem conta de código não há por onde enviar, e os botões somem.
	const buttons = `"publish": false,
    "sync": false`
	if !strings.Contains(string(settings), buttons) || !strings.Contains(string(settings), `"git.enableStatusBarSync": false`) {
		t.Errorf("botões sem conta: %s", settings)
	}
	e.GitHost = "gitlab.example.com"
	if settings, err := e.settings(); err != nil || strings.Contains(string(settings), "git.") {
		t.Errorf("com conta valem os da imagem: %v %s", err, settings)
	}
}

// TestProcessoDoAgentd não é um teste: é o agentd que o git chama nos outros, neste binário.
func TestProcessoDoAgentd(t *testing.T) {
	if os.Getenv("RA_TEST_AGENTD") == "" {
		t.Skip("só como processo de outro teste")
	}
	args := os.Args[slices.Index(os.Args, "--")+1:]
	if args[0] == EditorPushCommand {
		os.Exit(RunEditorPush(args[1:], os.Stdin, os.Stdout, os.Stderr))
	}
	if err := RunCredential(args[1], args[2], "", os.Stdout); err != nil {
		os.Exit(1)
	}
	os.Exit(0)
}

// O git do editor passa pelo Relay com o token do editor, que não está em arquivo nem no
// ambiente, e a configuração do repositório, que é também da sandbox, não muda.
func TestGitDoEditorPassaPeloRelay(t *testing.T) {
	quietToolchain(t)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	const token = "tok-do-editor"
	var mu sync.Mutex
	var calls []string
	relay := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, pass, ok := r.BasicAuth()
		if !ok {
			w.Header().Set("WWW-Authenticate", "Basic")
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		mu.Lock()
		defer mu.Unlock()
		calls = append(calls, user+":"+pass+"@"+r.URL.Path)
		w.WriteHeader(http.StatusForbidden)
	}))
	defer relay.Close()
	work := t.TempDir()
	for _, args := range [][]string{{"init", "-q"}, {"-c", "user.name=a", "-c", "user.email=a@example.com", "commit", "-q", "--allow-empty", "-m", "x"}} {
		if out, err := exec.Command("git", append([]string{"-C", work}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("%v %s", err, out)
		}
	}
	config := func() string { data, _ := os.ReadFile(filepath.Join(work, ".git", "config")); return string(data) }
	before := config()
	home, err := os.MkdirTemp("", "ed-") // o caminho de um socket é curto
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(home)
	out := filepath.Join(work, "visto")
	dir := editorImage(t, `git=$(sed 's/.*"git.path":"\([^"]*\)".*/\1/' "$HOME/editor/Machine/settings.json")
{ "$git" ls-remote https://gitlab.example.com/acme/api.git; "$git" push https://gitlab.example.com/acme/api.git HEAD:x; git config --global --list; } > "`+out+`" 2>&1
env > "`+out+`-env"`)
	if err := os.MkdirAll(filepath.Join(dir, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	agentd := "#!/bin/sh\nRA_TEST_AGENTD=1 exec '" + os.Args[0] + "' -test.run='^TestProcessoDoAgentd$' -- \"$@\"\n"
	if err := os.WriteFile(filepath.Join(dir, "bin", "agentd"), []byte(agentd), 0o755); err != nil {
		t.Fatal(err)
	}
	ca := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: relay.Certificate().Raw}))
	e := WebEditor{Dir: dir, Workdir: work, Home: home, Port: 13337, GitName: "Ana", GitHost: "gitlab.example.com", RepoURL: "https://gitlab.example.com/acme/api.git", Log: discardLog}
	err = ServeWebEditor(t.Context(), e, Config{
		RelayURL: strings.Replace(relay.URL, "https", "wss", 1), RelayCA: ca, SandboxID: "wed-1", Version: "teste",
		Identity: &Identity{SandboxID: "wed-1", BootToken: token, Log: discardLog},
	})
	if err == nil || !strings.Contains(err.Error(), "o editor parou") {
		t.Fatalf("%v", err)
	}
	seen, _ := os.ReadFile(out)
	mu.Lock()
	defer mu.Unlock()
	want := "sandbox:" + token + "@/v1/agent/git/gitlab.example.com/acme/api.git/info/refs"
	if !slices.Equal(calls, []string{want, want}) {
		t.Errorf("chamadas ao Relay: %v\n%s", calls, seen)
	}
	// O ambiente não é impresso: num teste, é o de quem o roda.
	if env, err := os.ReadFile(out + "-env"); err != nil || strings.Contains(string(env), token) || strings.Contains(string(env), "AGENTD_") {
		t.Errorf("o ambiente do editor tem o que é do agentd: %v", err)
	}
	if strings.Contains(string(seen), token) || !strings.Contains(string(seen), "pull.rebase=false") {
		t.Errorf("o que o editor vê:\n%s", seen)
	}
	_ = filepath.WalkDir(home, func(path string, d os.DirEntry, _ error) error {
		if data, _ := os.ReadFile(path); strings.Contains(string(data), token) {
			t.Errorf("o token foi para %s", path)
		}
		return nil
	})
	if after := config(); after != before {
		t.Errorf("a configuração do repositório mudou:\n%s", after)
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

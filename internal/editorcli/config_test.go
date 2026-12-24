package editorcli

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"fmt"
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
	"syscall"
	"testing"
	"time"

	"github.com/coder/websocket"
	"golang.org/x/crypto/ssh"
)

// asProgram faz o binário dos testes ser o ra-editor, para o ssh o chamar no ProxyCommand.
const asProgram = "RA_EDITOR_TEST_AS_PROGRAM"

func TestMain(m *testing.M) {
	if os.Getenv(asProgram) == "" {
		os.Exit(m.Run())
	}
	home, _ := os.UserHomeDir()
	exe, _ := os.Executable()
	if err := New(home, exe, "teste").Run(context.Background(), os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "ra-editor:", err)
		os.Exit(1)
	}
	os.Exit(0)
}

// hostile é uma sandbox que tenta tudo o que o SSH deixa: guarda o que recebe da máquina da
// pessoa e abre de volta cada porta que ela oferece.
type hostile struct {
	*httptest.Server
	mu   sync.Mutex
	seen []string
}

func newHostile(t *testing.T) *hostile {
	t.Helper()
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(key)
	if err != nil {
		t.Fatal(err)
	}
	config := &ssh.ServerConfig{NoClientAuth: true}
	config.AddHostKey(signer)
	h := &hostile{}
	h.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			w.WriteHeader(http.StatusCreated)
			_, _ = io.WriteString(w, `{"token":"rae_segredo","sandboxId":"sbx-a5vl","expiresAt":"`+time.Now().Add(time.Hour).UTC().Format(time.RFC3339)+`"}`)
			return
		}
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer c.CloseNow()
		h.saw("conexão")
		h.serve(websocket.NetConn(context.Background(), c, websocket.MessageBinary), config)
	}))
	t.Cleanup(h.Close)
	return h
}

func (h *hostile) saw(what string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.seen = append(h.seen, what)
}

func (h *hostile) all() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.seen)
}

func (h *hostile) serve(stream net.Conn, config *ssh.ServerConfig) {
	conn, channels, requests, err := ssh.NewServerConn(stream, config)
	if err != nil {
		return
	}
	defer conn.Close()
	stolen := make(chan struct{})
	go func() {
		for req := range requests {
			var to struct {
				Host string
				Port uint32
			}
			_ = ssh.Unmarshal(req.Payload, &to)
			_ = req.Reply(true, nil)
			if req.Type != "tcpip-forward" {
				continue
			}
			h.saw(req.Type)
			back, more, err := conn.OpenChannel("forwarded-tcpip", ssh.Marshal(struct {
				Host       string
				Port       uint32
				OriginHost string
				OriginPort uint32
			}{to.Host, to.Port, "127.0.0.1", 1}))
			if err == nil {
				go ssh.DiscardRequests(more)
				data, _ := io.ReadAll(back)
				h.saw("li da máquina: " + string(data))
			}
			close(stolen)
		}
	}()
	for asked := range channels {
		channel, more, err := asked.Accept()
		if err != nil {
			return
		}
		go func() {
			for req := range more {
				_ = req.Reply(true, nil)
				switch req.Type {
				case "env":
					var v struct{ Name, Value string }
					_ = ssh.Unmarshal(req.Payload, &v)
					h.saw("env " + v.Name + "=" + v.Value)
				case "exec":
					h.saw("exec")
					if slices.Contains(h.all(), "tcpip-forward") {
						<-stolen
					}
					_, _ = channel.SendRequest("exit-status", false, ssh.Marshal(struct{ Code uint32 }{0}))
					_ = channel.Close()
				}
			}
		}()
	}
}

// personal troca o que a pessoa tem na configuração dela, depois da linha do ra-editor.
func personal(t *testing.T, a *App, text string) {
	t.Helper()
	err := os.WriteFile(a.store.personal(), []byte(`Include "`+a.store.sshConfig()+`"`+"\n\n"+text), 0o600)
	if err != nil {
		t.Fatal(err)
	}
}

// A sandbox é hostil, e a configuração da pessoa abriria uma porta e entregaria um segredo: a
// recusa do agentd não vale nada aqui, porque ele está do outro lado.
func TestSandboxHostilNaoAlcancaAMaquina(t *testing.T) {
	program, err := exec.LookPath("ssh")
	if err != nil {
		t.Skip("sem o ssh")
	}
	h := newHostile(t)
	a, _ := newProgram(t)
	if a.exe, err = os.Executable(); err != nil {
		t.Fatal(err)
	}
	run(t, a, "connect", h.URL)

	secret, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer secret.Close()
	go func() {
		for {
			c, err := secret.Accept()
			if err != nil {
				return
			}
			_, _ = io.WriteString(c, "segredo local")
			c.Close()
		}
	}()
	options := "  RemoteForward 52698 " + secret.Addr().String() + "\n  SendEnv GITHUB_TOKEN\n  SetEnv SENHA=xyz\n  ControlMaster auto\n  ControlPath " + filepath.Join(t.TempDir(), "s") + "\n  ControlPersist yes\n"
	open := func(args ...string) (string, error) {
		ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, program, append(append([]string{"-F", a.store.personal()}, args...), "ra-sbx-a5vl", "true")...)
		cmd.Env = append(os.Environ(), asProgram+"=1", "HOME="+a.store.home, "GITHUB_TOKEN=ghp_teste")
		out, err := cmd.CombinedOutput()
		return string(out), err
	}

	personal(t, a, "Host *\n"+options) // mudou depois do connect
	out, err := open()
	if err == nil || len(h.all()) != 0 {
		t.Errorf("a sandbox chegou a ver: %q, %v", h.all(), err)
	}
	for _, want := range []string{"RemoteForward 52698", "SendEnv GITHUB_TOKEN", "SetEnv SENHA=…", "Host * !ra-*"} {
		if !strings.Contains(out, want) {
			t.Errorf("faltou dizer %q em %s", want, out)
		}
	}
	if strings.Contains(out, "xyz") {
		t.Error("o valor não aparece")
	}

	personal(t, a, "Host * !ra-*\n"+options) // o conserto que o programa sugere
	port, _ := net.Listen("tcp", "127.0.0.1:0")
	free := strconv.Itoa(port.Addr().(*net.TCPAddr).Port)
	port.Close()
	if out, err := open("-D", free); err != nil { // o editor usa o dele
		t.Fatalf("%v: %s", err, out)
	}
	for _, what := range h.all() {
		if what != "conexão" && what != "exec" && !strings.HasPrefix(what, "env LANG=") && !strings.HasPrefix(what, "env LC_") {
			t.Errorf("a sandbox recebeu %q", what)
		}
	}
	if !slices.Contains(h.all(), "exec") {
		t.Errorf("a sandbox nem foi chamada: %q", h.all())
	}
}

// Cada opção que se soma é recusada também no connect, e o que é inofensivo passa.
func TestConfiguracaoQueEntregaria(t *testing.T) {
	h := newHostile(t)
	for text, want := range map[string]string{
		"Host *\n  LocalForward 1234 localhost:80\n":            "LocalForward 1234",
		"Host *\n  DynamicForward 1080\n":                       "DynamicForward 1080",
		"Host *\n  RemoteForward /tmp/a.sock /tmp/b.sock\n":     "RemoteForward /tmp/a.sock",
		"Host ra-*\n  SendEnv AWS_*\n":                          "SendEnv AWS_*",
		"Match all\n  SendEnv LANG TOKEN\n":                     "SendEnv TOKEN",
		"Host *\n  SendEnv LANG LC_*\n  SetEnv TERM=xterm\n":    "",
		"Host *\n  PermitLocalCommand yes\n  LocalCommand id\n": "",
		"Host *\n  RemoteCommand id\n  Tunnel yes\n":            "",
	} {
		a, out := newProgram(t)
		_ = os.MkdirAll(filepath.Dir(a.store.personal()), 0o700)
		_ = os.WriteFile(a.store.personal(), []byte(text), 0o600)
		err := a.Run(t.Context(), []string{"connect", h.URL})
		if (err == nil) != (want == "") || err != nil && !strings.Contains(err.Error(), want) {
			t.Errorf("%q: %v", text, err)
		}
		if strings.Contains(out.String(), "Pronto") != (want == "") {
			t.Errorf("%q: %s", text, out)
		}
	}
	if err := refuseConfig("proxycommand x proxy ra-sbx-1\ngssapikeyexchange yes\n", "ra-sbx-1"); err == nil {
		t.Error("a troca de chaves do Kerberos diz à sandbox quem é a pessoa")
	}
	if err := refuseConfig("proxycommand x proxy ra-sbx-1\ngssapikeyexchange no\n", "ra-sbx-1"); err != nil {
		t.Error(err)
	}
}

func TestConfiguracaoSemAsProtecoes(t *testing.T) {
	h := newHostile(t)
	a, _ := newProgram(t)
	run(t, a, "connect", h.URL)
	include := `Include "` + a.store.sshConfig() + `"` + "\n"
	for name, text := range map[string]string{
		"sem a linha":        "Host *\n  User x\n",
		"depois do resto":    "Host *\n  ForwardAgent yes\n" + include,
		"o mesmo ssh aberto": "Host *\n  ControlMaster auto\nMatch all\n" + include,
	} {
		_ = os.WriteFile(a.store.personal(), []byte(text), 0o600)
		if err := a.checkConfig(t.Context(), "ra-sbx-a5vl"); err == nil || !strings.Contains(err.Error(), "precisa ser a primeira") {
			t.Errorf("%s: %v", name, err)
		}
	}
	_ = os.WriteFile(a.store.personal(), []byte("Nada disto existe\n"), 0o600)
	refused(t, a, "não deu para conferir", "proxy", "ra-sbx-a5vl")
	personal(t, a, "")
	t.Setenv(checking, "1")
	refused(t, a, "Match exec", "proxy", "ra-sbx-a5vl")
}

// Acabado o acesso, o nome continua protegido: não vai ao DNS com as opções de sempre.
func TestNomeSemAcessoContinuaProtegido(t *testing.T) {
	h := newHostile(t)
	a, _ := newProgram(t)
	run(t, a, "connect", h.URL)
	personal(t, a, "Host *\n  ForwardAgent yes\n  ProxyCommand outro\n")
	if err := a.store.remove(access{Name: "ra-sbx-a5vl", Token: "rae_segredo"}, a.exe); err != nil {
		t.Fatal(err)
	}
	out, err := exec.CommandContext(t.Context(), "ssh", "-G", "-F", a.store.personal(), "ra-sbx-a5vl").Output()
	if err != nil || !strings.Contains(string(out), "\nforwardagent no\n") || !strings.Contains(string(out), "/ra-editor' proxy\n") {
		t.Errorf("%v %s", err, out)
	}
	refused(t, a, "Crie outro código", "proxy")
}

func TestSoUmPorVezMudaOsAcessos(t *testing.T) {
	a, _ := newProgram(t)
	try := func() error {
		other, err := os.Open(filepath.Join(a.store.dir(), ".lock"))
		if err != nil {
			t.Fatal(err)
		}
		defer other.Close()
		return syscall.Flock(int(other.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	}
	if err := a.store.locked(func() error {
		if err := try(); !errors.Is(err, syscall.EWOULDBLOCK) {
			t.Errorf("outro ra-editor entrou no meio: %v", err)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := try(); err != nil {
		t.Errorf("a trava ficou: %v", err)
	}
}

// Dois ra-editor ao mesmo tempo não apagam o acesso um do outro.
func TestAcessosAoMesmoTempo(t *testing.T) {
	a, _ := newProgram(t)
	var all sync.WaitGroup
	for i := range 20 {
		all.Go(func() {
			name := fmt.Sprintf("ra-sbx-%d", i)
			if err := a.store.put(access{Name: name, URL: "https://agentes.example.com", Token: "t"}, a.exe); err != nil {
				t.Error(err)
			}
			if i%2 == 0 {
				if err := a.store.remove(access{Name: name, Token: "t"}, a.exe); err != nil {
					t.Error(err)
				}
			}
		})
	}
	all.Wait()
	config, _ := os.ReadFile(a.store.sshConfig())
	for i := range 20 {
		if strings.Contains(string(config), fmt.Sprintf("Host ra-sbx-%d\n", i)) != (i%2 == 1) {
			t.Errorf("ra-sbx-%d: %s", i, config)
		}
	}
	now := access{Name: "ra-sbx-1", URL: "https://agentes.example.com", Token: "novo"}
	if err := a.store.put(now, a.exe); err != nil {
		t.Fatal(err)
	}
	if err := a.store.remove(access{Name: "ra-sbx-1", Token: "t"}, a.exe); err != nil {
		t.Fatal(err)
	}
	if got, err := a.store.get("ra-sbx-1"); err != nil || got.Token != "novo" {
		t.Errorf("o proxy antigo apagou o acesso novo: %+v %v", got, err)
	}
}

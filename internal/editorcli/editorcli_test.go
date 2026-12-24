package editorcli

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

// server é a plataforma: aceita um código e uma credencial.
type server struct {
	*httptest.Server
	reply  string // o corpo da troca
	refuse int    // o status com que a conexão é recusada
	cut    string // o motivo com que ela cai
	seen   []string
}

func newServer(t *testing.T) *server {
	t.Helper()
	s := &server{}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		s.seen = append(s.seen, r.Method+" "+r.URL.Path+" "+r.Header.Get("Authorization"))
		deny := func(status int, msg string) {
			w.WriteHeader(status)
			_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]string{"message": msg}})
		}
		switch {
		case s.refuse != 0:
			deny(s.refuse, "não dá\x1b[31m")
		case r.Method == http.MethodPost && !strings.Contains(string(body), `"code":"rac_certo"`):
			deny(http.StatusUnauthorized, "este código não vale mais")
		case r.Method == http.MethodPost:
			w.WriteHeader(http.StatusCreated)
			_, _ = io.WriteString(w, s.reply)
		case r.Method == http.MethodDelete:
			w.WriteHeader(http.StatusNoContent)
		default:
			c, err := websocket.Accept(w, r, nil)
			if err != nil {
				return
			}
			defer c.CloseNow()
			_, data, _ := c.Read(r.Context())
			_ = c.Write(r.Context(), websocket.MessageBinary, append([]byte("eco "), data...))
			if s.cut != "" {
				c.Close(websocket.StatusPolicyViolation, s.cut)
				return
			}
			_, _, _ = c.Read(r.Context())
		}
	}))
	t.Cleanup(s.Close)
	s.reply = `{"token":"rae_segredo","sandboxId":"sbx-a5vl","expiresAt":"` + time.Now().Add(time.Hour).UTC().Format(time.RFC3339) + `"}`
	return s
}

func newProgram(t *testing.T) (*App, *bytes.Buffer) {
	t.Helper()
	out := &bytes.Buffer{}
	a := New(t.TempDir(), "/opt/com espaço/100%/ra-editor", "1.2.3")
	a.out, a.err, a.in = out, out, strings.NewReader("rac_certo\n")
	return a, out
}

func run(t *testing.T, a *App, args ...string) {
	t.Helper()
	if err := a.Run(t.Context(), args); err != nil {
		t.Fatalf("%v: %v", args, err)
	}
}

func refused(t *testing.T, a *App, want string, args ...string) {
	t.Helper()
	if err := a.Run(t.Context(), args); err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("%v: esperava %q, veio %v", args, want, err)
	}
}

func TestLigarEDesligar(t *testing.T) {
	s := newServer(t)
	a, out := newProgram(t)
	ssh := filepath.Join(a.store.home, ".ssh", "config")
	_ = os.MkdirAll(filepath.Dir(ssh), 0o700)
	_ = os.MkdirAll(a.store.dir(), 0o755) // já existia, mais aberta
	if err := os.WriteFile(ssh, []byte("Host *\n  ForwardAgent yes\n  UserKnownHostsFile ~/.ssh/known_hosts\n"), 0o640); err != nil {
		t.Fatal(err)
	}
	run(t, a, "connect", s.URL+"/alguma/pagina")
	a.in = strings.NewReader("rac_certo\n")
	run(t, a, "connect", s.URL) // de novo: nada se repete
	if strings.Contains(out.String(), "rae_") || !strings.Contains(out.String(), "ssh-remote+ra-sbx-a5vl") {
		t.Errorf("o que a pessoa lê: %s", out)
	}

	for path, want := range map[string]os.FileMode{a.store.dir(): 0o700, a.store.file("ra-sbx-a5vl"): 0o600, a.store.sshConfig(): 0o600, ssh: 0o640} {
		if info, err := os.Stat(path); err != nil || info.Mode().Perm() != want {
			t.Errorf("%s: %v %v", path, info.Mode(), err)
		}
	}
	config, _ := os.ReadFile(ssh)
	generated, _ := os.ReadFile(a.store.sshConfig())
	if strings.Count(string(config), "Include ") != 1 || !strings.HasSuffix(string(config), "known_hosts\n") {
		t.Errorf("a configuração da pessoa: %s", config)
	}
	if strings.Contains(string(generated)+string(config), "rae_") {
		t.Error("a credencial fica só no arquivo dela")
	}

	run(t, a, "list")
	if !strings.Contains(out.String(), "ra-sbx-a5vl  "+s.URL+"  vale até") {
		t.Errorf("lista: %s", out)
	}
	run(t, a, "disconnect", "ra-sbx-a5vl")
	if last := s.seen[len(s.seen)-1]; last != "DELETE /api/v1/editor/access Bearer rae_segredo" {
		t.Errorf("a plataforma soube: %s", last)
	}
	if generated, _ := os.ReadFile(a.store.sshConfig()); strings.Contains(string(generated), "a5vl") {
		t.Errorf("sobrou: %s", generated)
	}
	out.Reset()
	run(t, a, "list")
	run(t, a, "version")
	if out.String() != "Nenhum acesso nesta máquina.\n1.2.3\n" {
		t.Errorf("%q", out)
	}
}

// O ssh da máquina lê a configuração, e o que protege a pessoa vence o que ela já tinha.
func TestOSSHLeAConfiguracao(t *testing.T) {
	ssh, err := exec.LookPath("ssh")
	if err != nil {
		t.Skip("sem o ssh")
	}
	s := newServer(t)
	a, _ := newProgram(t)
	path := filepath.Join(a.store.home, ".ssh", "config")
	_ = os.MkdirAll(filepath.Dir(path), 0o700)
	_ = os.WriteFile(path, []byte("Host *\n  ForwardAgent yes\n  ForwardX11 yes\n  PubkeyAuthentication yes\n  StrictHostKeyChecking yes\n  HostbasedAuthentication yes\n  GSSAPIAuthentication yes\n  UpdateHostKeys yes\n  LogLevel DEBUG\n  ControlMaster auto\n  ControlPath /tmp/x\n  ControlPersist yes\n  CanonicalizeHostname always\n  CanonicalDomains example.com\n  Tunnel yes\n  User eu\n"), 0o600)
	run(t, a, "connect", s.URL)
	out, err := exec.CommandContext(t.Context(), ssh, "-G", "-F", path, "ra-sbx-a5vl").CombinedOutput()
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	got := "\n" + string(out)
	for _, want := range []string{
		"\nforwardagent no\n", "\nforwardx11 no\n", "\npubkeyauthentication false\n", "\npasswordauthentication no\n", "\nkbdinteractiveauthentication no\n",
		"\nidentityagent none\n", "\nuserknownhostsfile /dev/null\n", "\npermitlocalcommand no\n", "\ntunnel false\n", "\nstricthostkeychecking false\n",
		"\npreferredauthentications none\n", "\nidentitiesonly yes\n", "\nupdatehostkeys false\n", "\nglobalknownhostsfile /dev/null\n", "\nloglevel ERROR\n",
		"\nhostbasedauthentication no\n", "\ngssapiauthentication no\n", "\ncontrolmaster false\n", "\ncontrolpersist no\n", "\ncanonicalizehostname false\n", "\nuser dev\n", "\nserveraliveinterval 15\n", "\nserveralivecountmax 3\n",
		"\nproxycommand '/opt/com espaço/100%%/ra-editor' proxy ra-sbx-a5vl\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("faltou %q em %s", want, got)
		}
	}
	if strings.Contains(got, "\ncontrolpath ") {
		t.Errorf("uma conexão compartilhada segura a sandbox ligada: %s", got)
	}
	if out, _ := exec.CommandContext(t.Context(), ssh, "-G", "-F", path, "outro").CombinedOutput(); !strings.Contains(string(out), "forwardagent yes") {
		t.Errorf("os outros endereços da pessoa mudaram: %s", out)
	}
}

func TestLigarRecusa(t *testing.T) {
	s := newServer(t)
	a, _ := newProgram(t)
	refused(t, a, "https://", "connect", "http://agentes.example.com")
	refused(t, a, "https://", "connect", "http://nome.localhost") // iria ao DNS ou a um proxy, sem TLS
	refused(t, a, "inválido", "connect", "agentes")
	refused(t, a, "inválido", "connect", "https://u:s@agentes.example.com")
	refused(t, a, "uso:")
	refused(t, a, "uso:", "connect")

	a.in = strings.NewReader("  \n")
	refused(t, a, "nenhum código", "connect", s.URL)
	a.in = strings.NewReader("rac_errado")
	refused(t, a, "este código não vale mais", "connect", s.URL)
	for _, reply := range []string{`{"token":"rae_x","sandboxId":"../../x"}`, `{"token":"rae_x","sandboxId":"x\n  ProxyCommand rm"}`, `{"sandboxId":"sbx-1"}`} {
		s.reply = reply
		a.in = strings.NewReader("rac_certo\n")
		refused(t, a, "não entende", "connect", s.URL)
	}
	s.reply = "<html>"
	a.in = strings.NewReader("rac_certo\n")
	refused(t, a, "", "connect", s.URL)

	other := httptest.NewServer(http.RedirectHandler(s.URL, http.StatusTemporaryRedirect))
	defer other.Close()
	before := len(s.seen)
	a.in = strings.NewReader("rac_certo\n")
	refused(t, a, "respondeu 307", "connect", other.URL)
	if len(s.seen) != before {
		t.Error("o código seguiu para outro endereço")
	}

	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	waiting, writer := io.Pipe()
	defer writer.Close()
	a.in = waiting
	if err := a.Run(canceled, []string{"connect", s.URL}); err == nil || err.Error() != "cancelado" {
		t.Errorf("Ctrl-C: %v", err)
	}
}

func TestProxyLevaOsBytes(t *testing.T) {
	s := newServer(t)
	a, out := newProgram(t)
	run(t, a, "connect", s.URL)
	out.Reset()
	a.in = strings.NewReader("SSH-2.0-teste")
	run(t, a, "proxy", "ra-sbx-a5vl")
	if got := out.String(); got != "eco SSH-2.0-teste" && got != "" { // a despedida pode chegar antes do eco
		t.Errorf("%q", got)
	}
	in, writer := io.Pipe()
	defer writer.Close()
	go func() { _, _ = io.WriteString(writer, "oi") }()
	a.in = in
	s.cut = "o acesso acabou:\x1b[31m encerrado na plataforma"
	out.Reset()
	refused(t, a, "acabou: [31m encerrado na plataforma.\nCrie outro código", "proxy", "ra-sbx-a5vl")
	if out.String() != "eco oi" {
		t.Errorf("%q", out)
	}
}

// Uma credencial morta não é tentada de novo: some da máquina, e a pessoa sabe o que fazer.
func TestProxyComCredencialMorta(t *testing.T) {
	s := newServer(t)
	a, _ := newProgram(t)
	run(t, a, "connect", s.URL)
	s.refuse = http.StatusServiceUnavailable
	refused(t, a, "não dá [31m", "proxy", "ra-sbx-a5vl")
	refused(t, a, "continua valendo", "disconnect", "ra-sbx-a5vl")
	s.refuse = http.StatusUnauthorized
	refused(t, a, "Crie outro código na página da sessão e rode: ra-editor connect "+s.URL, "proxy", "ra-sbx-a5vl")
	refused(t, a, "não há acesso", "proxy", "ra-sbx-a5vl")

	s.refuse = 0
	a.in = strings.NewReader("rac_certo\n")
	run(t, a, "connect", s.URL)
	s.refuse = http.StatusUnauthorized
	run(t, a, "disconnect", "ra-sbx-a5vl") // a plataforma já o tinha encerrado
	s.refuse = 0

	a.in = strings.NewReader("rac_certo\n")
	run(t, a, "connect", s.URL)
	a.now = func() time.Time { return time.Now().Add(2 * time.Hour) }
	run(t, a, "list")
	before := len(s.seen)
	refused(t, a, "o acesso venceu", "proxy", "ra-sbx-a5vl")
	if len(s.seen) != before {
		t.Error("vencida, ela nem sai da máquina")
	}
	s.Close()
	a.now, a.in = time.Now, strings.NewReader("rac_certo\n")
	refused(t, a, "sem resposta", "connect", s.URL)
}

func TestArquivosEstragados(t *testing.T) {
	s := newServer(t)
	a, out := newProgram(t)
	run(t, a, "connect", s.URL)
	refused(t, a, "não há acesso", "disconnect", "../../etc/passwd")
	refused(t, a, "não há acesso", "disconnect", "ra-sbx-outra")
	file := a.store.file("ra-sbx-a5vl")
	_ = os.WriteFile(file, []byte(`{"name":"ra-sbx-a5vl","url":"http://agentes.example.com","token":"x"}`), 0o600)
	refused(t, a, "https://", "proxy", "ra-sbx-a5vl")
	_ = os.WriteFile(file, []byte("{"), 0o600)
	refused(t, a, "estragado", "proxy", "ra-sbx-a5vl")

	// Os outros continuam funcionando.
	s.reply = strings.Replace(s.reply, "sbx-a5vl", "sbx-b6wm", 1)
	a.in = strings.NewReader("rac_certo\n")
	run(t, a, "connect", s.URL)
	out.Reset()
	run(t, a, "list")
	if !strings.Contains(out.String(), "estragado") || !strings.Contains(out.String(), "ra-sbx-b6wm") {
		t.Errorf("%s", out)
	}
	run(t, a, "disconnect", "ra-sbx-b6wm")
}

// Quem guarda a configuração num repositório de dotfiles continua com o link.
func TestConfiguracaoQueEhUmLink(t *testing.T) {
	s := newServer(t)
	a, _ := newProgram(t)
	kept, link := filepath.Join(a.store.home, "dotfiles"), filepath.Join(a.store.home, ".ssh", "config")
	_ = os.MkdirAll(filepath.Dir(link), 0o700)
	_ = os.WriteFile(kept, []byte("Host x\n"), 0o600)
	if err := os.Symlink(kept, link); err != nil {
		t.Fatal(err)
	}
	run(t, a, "connect", s.URL)
	if target, err := os.Readlink(link); err != nil || target != kept {
		t.Errorf("%q %v", target, err)
	}
	if data, _ := os.ReadFile(kept); !strings.HasSuffix(string(data), "\nHost x\n") || !strings.Contains(string(data), "Include") {
		t.Errorf("%s", data)
	}
}

// O que não deu para gravar é dito, e a configuração da pessoa fica como estava.
func TestDiscoQueRecusa(t *testing.T) {
	s := newServer(t)
	for name, spoil := range map[string]func(a *App) error{
		"a pasta de configuração é um arquivo": func(a *App) error {
			return os.WriteFile(filepath.Join(a.store.home, ".config"), nil, 0o600)
		},
		"a credencial é uma pasta": func(a *App) error {
			return os.MkdirAll(filepath.Join(a.store.file("ra-sbx-a5vl"), "x"), 0o700)
		},
		"a configuração do ssh é uma pasta": func(a *App) error {
			return os.MkdirAll(filepath.Join(a.store.sshConfig(), "x"), 0o700)
		},
		"a pasta do ssh é um arquivo": func(a *App) error {
			return os.WriteFile(filepath.Join(a.store.home, ".ssh"), nil, 0o600)
		},
		"a configuração da pessoa é uma pasta": func(a *App) error {
			return os.MkdirAll(filepath.Join(a.store.home, ".ssh", "config"), 0o700)
		},
	} {
		t.Run(name, func(t *testing.T) {
			a, out := newProgram(t)
			s.seen = nil
			if err := spoil(a); err != nil {
				t.Fatal(err)
			}
			if err := a.Run(t.Context(), []string{"connect", s.URL}); err == nil {
				t.Error("aceitou")
			}
			// Ou o código não foi gasto, ou a credencial que ninguém guardou foi encerrada.
			if n := len(s.seen); n != 0 && !strings.HasPrefix(s.seen[n-1], "DELETE") {
				t.Errorf("sobrou um acesso na plataforma: %q", s.seen)
			}
			if strings.Contains(out.String(), "Pronto") {
				t.Errorf("%s", out)
			}
			if left, _ := filepath.Glob(filepath.Join(a.store.dir(), ".ra-editor-*")); len(left) != 0 {
				t.Errorf("sobrou %q, com a credencial", left)
			}
		})
	}
}

func TestCodigoQueNaoChega(t *testing.T) {
	s := newServer(t)
	a, _ := newProgram(t)
	a.in = strings.NewReader("\n")
	refused(t, a, "nenhum código", "connect", s.URL)
	in, writer := io.Pipe()
	defer writer.Close()
	a.in = in
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := a.Run(ctx, []string{"connect", s.URL}); err == nil || err.Error() != "cancelado" {
		t.Errorf("%v", err)
	}
	if len(s.seen) != 0 {
		t.Errorf("%q", s.seen)
	}
}

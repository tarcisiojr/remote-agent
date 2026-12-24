package agentd

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/coder/websocket"
	"golang.org/x/crypto/ssh"

	"remote-agents/internal/protocol"
	"remote-agents/internal/relay"
)

// editorScene é um agentd que aceita editores, com o Relay de verdade na frente.
type editorScene struct {
	srv *relay.Server
	url string
}

func startEditor(t *testing.T, e *EditorServer) editorScene {
	t.Helper()
	return startEditorBeside(t, e, 1)
}

// startEditorBeside é startEditor com tools como a porta das ferramentas do agente.
func startEditorBeside(t *testing.T, e *EditorServer, tools int) editorScene {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("BASH_ENV", "")
	srv, ts := startRelay(t)
	cfg := testConfig(t, ts)
	if e != nil {
		e.Log = discardLog
		cfg.Editor, cfg.LocalPort = e, tools
	}
	startAgentWith(t, srv, cfg, newFakeSessions("s1"), newFakeSpawner())
	return editorScene{srv, wsBase(ts) + "/v1/sandboxes/sbx-1/editor"}
}

// dial abre o SSH como o ssh da pessoa faz, sem chave nem senha.
func (s editorScene) dial(t *testing.T) *ssh.Client {
	t.Helper()
	conn, _, err := websocket.Dial(testCtx(t), s.url, nil)
	if err != nil {
		t.Fatal(err)
	}
	stream := websocket.NetConn(context.Background(), conn, websocket.MessageBinary)
	c, channels, requests, err := ssh.NewClientConn(stream, "sandbox", &ssh.ClientConfig{User: "dev", HostKeyCallback: ssh.InsecureIgnoreHostKey()})
	if err != nil {
		t.Fatal(err)
	}
	client := ssh.NewClient(c, channels, requests)
	t.Cleanup(func() { client.Close() })
	return client
}

func session(t *testing.T, c *ssh.Client) *ssh.Session {
	t.Helper()
	s, err := c.NewSession()
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestEditorRodaComandosNaSandbox(t *testing.T) {
	t.Setenv("AGENTD_GIT_NAME", "não é da pessoa")
	env := &EnvFile{Path: filepath.Join(t.TempDir(), "env")}
	if err := env.Set("DO_COFRE", "valor de agora", false); err != nil {
		t.Fatal(err)
	}
	asked := 0
	scene := startEditor(t, &EditorServer{Env: env, Variables: func(context.Context) (bool, error) { asked++; return false, nil }})
	c := scene.dial(t)

	s := session(t, c)
	if err := s.Setenv("LC_ALL", "C"); err != nil {
		t.Errorf("o idioma é aceito: %v", err)
	}
	if err := s.Setenv("LD_PRELOAD", "/tmp/x.so"); err == nil {
		t.Error("outra variável mudaria os programas da sandbox")
	}
	s.Stdin = strings.NewReader("da entrada")
	var errs bytes.Buffer
	s.Stderr = &errs
	out, err := s.Output(`cat; echo " $DO_COFRE $LC_ALL [$AGENTD_GIT_NAME]"; pwd; echo ruim >&2; exit 7`)
	home, _ := filepath.EvalSymlinks(os.Getenv("HOME"))
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	if len(lines) != 2 || lines[0] != "da entrada valor de agora C []" || lines[1] != os.Getenv("HOME") && lines[1] != home || errs.String() != "ruim\n" {
		t.Errorf("saída %q, erros %q", out, errs.String())
	}
	if exit, ok := errors.AsType[*ssh.ExitError](err); !ok || exit.ExitStatus() != 7 {
		t.Errorf("código de saída: %v", err)
	}
	if asked != 1 {
		t.Errorf("as variáveis são conferidas a cada conexão: %d", asked)
	}

	// Sem comando, é um shell que lê a entrada: é por ele que o VS Code instala a parte dele.
	s = session(t, c)
	in, _ := s.StdinPipe()
	read, _ := s.StdoutPipe()
	if err := s.Shell(); err != nil {
		t.Fatal(err)
	}
	if err := s.Shell(); err == nil {
		t.Error("um canal roda um programa só")
	}
	_, _ = io.WriteString(in, "echo pelo-shell; exit\n")
	if out, _ := io.ReadAll(read); string(out) != "pelo-shell\n" {
		t.Errorf("shell: %q", out)
	}
}

func TestEditorAbreUmTerminal(t *testing.T) {
	c := startEditor(t, &EditorServer{}).dial(t)
	s := session(t, c)
	if err := s.WindowChange(10, 10); err != nil { // sem terminal, não faz nada
		t.Fatal(err)
	}
	if err := s.RequestPty("xterm-teste", 30, 100, ssh.TerminalModes{}); err != nil {
		t.Fatal(err)
	}
	in, _ := s.StdinPipe()
	out, _ := s.StdoutPipe()
	if err := s.Start(`stty size; echo "$TERM"; read -r _; stty size; exit 3`); err != nil {
		t.Fatal(err)
	}
	until := func(want string) {
		t.Helper()
		var got strings.Builder
		one := make([]byte, 1)
		for !strings.Contains(got.String(), want) {
			if _, err := out.Read(one); err != nil {
				t.Fatalf("esperava %q em %q: %v", want, got.String(), err)
			}
			got.Write(one)
		}
	}
	until("30 100")
	until("xterm-teste")
	if err := s.WindowChange(40, 120); err != nil {
		t.Fatal(err)
	}
	_, _ = io.WriteString(in, "\n")
	until("40 120")
	if exit, ok := errors.AsType[*ssh.ExitError](s.Wait()); !ok || exit.ExitStatus() != 3 {
		t.Error("o código de saída do terminal se perdeu")
	}
}

// A sandbox é hostil, e a máquina da pessoa também não pode usá-la de ponte: só o localhost
// dela, menos a porta das ferramentas do agente, e nada no sentido contrário.
func TestEditorSoAlcancaOLocalhostDaSandbox(t *testing.T) {
	port, tools := echoServer(t, "tcp4", "127.0.0.1:0"), echoServer(t, "tcp4", "127.0.0.1:0")
	c := startEditorBeside(t, &EditorServer{}, tools).dial(t)

	conn, err := c.Dial("tcp", net.JoinHostPort("localhost", strconv.Itoa(port)))
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.WriteString(conn, "oi\n")
	if got, _ := io.ReadAll(conn); string(got) != "eco oi\n" {
		t.Errorf("pela porta: %q", got)
	}
	conn.Close()

	for name, addr := range map[string]string{
		"outra máquina":           "192.0.2.1:80",
		"um nome":                 "example.com:80",
		"a porta das ferramentas": net.JoinHostPort("127.0.0.1", strconv.Itoa(tools)),
		"porta inválida":          "127.0.0.1:0",
	} {
		_, err := c.Dial("tcp", addr)
		if refused, ok := errors.AsType[*ssh.OpenChannelError](err); !ok || refused.Reason != ssh.Prohibited {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := c.Listen("tcp", "127.0.0.1:0"); err == nil {
		t.Error("a sandbox não abre portas na máquina da pessoa")
	}
	if _, err := c.Dial("unix", "/tmp/qualquer.sock"); err == nil {
		t.Error("os sockets locais entregam a credencial do git")
	}
	s := session(t, c)
	for _, kind := range []string{"auth-agent-req@openssh.com", "x11-req"} {
		if ok, err := s.SendRequest(kind, true, nil); ok || err != nil {
			t.Errorf("%s: %v %v", kind, ok, err)
		}
	}
}

func TestEditorSFTP(t *testing.T) {
	real := sftpServers
	t.Cleanup(func() { sftpServers = real })
	path := filepath.Join(t.TempDir(), "sftp-server")
	c := startEditor(t, &EditorServer{}).dial(t)

	sftpServers = []string{path}
	if err := session(t, c).RequestSubsystem("sftp"); err == nil {
		t.Error("sem o programa, o pedido é recusado")
	}
	if err := os.WriteFile(path, []byte("#!/bin/sh\necho sou o sftp\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	s := session(t, c)
	out, _ := s.StdoutPipe()
	if err := s.RequestSubsystem("sftp"); err != nil {
		t.Fatal(err)
	}
	if got, _ := io.ReadAll(out); string(got) != "sou o sftp\n" {
		t.Errorf("%q", got)
	}
	if err := session(t, c).RequestSubsystem("netconf"); err == nil {
		t.Error("só o sftp")
	}
}

// O que a conexão abriu acaba com ela, e o Relay a conta enquanto dura.
func TestEditorAcabaComAConexao(t *testing.T) {
	scene := startEditor(t, &EditorServer{})
	c := scene.dial(t)
	editors := func() int { return scene.srv.Hub().List()[0].Editors }
	if !scene.srv.Hub().List()[0].Editor || editors() != 1 {
		t.Errorf("o Relay diz que ela aceita editores e conta um: %+v", scene.srv.Hub().List()[0])
	}
	s := session(t, c)
	out, _ := s.StdoutPipe()
	if err := s.Start("sleep 600 & echo $!; wait"); err != nil { // o aviso chega ao grupo, e não só ao bash
		t.Fatal(err)
	}
	line := make([]byte, 16)
	n, _ := out.Read(line)
	pid, err := strconv.Atoi(strings.TrimSpace(string(line[:n])))
	if err != nil {
		t.Fatal(err)
	}
	c.Close()
	waitFor(t, func() bool { return editors() == 0 && errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) })
}

func TestEditorAvisaOProcesso(t *testing.T) {
	c := startEditor(t, &EditorServer{}).dial(t)
	s := session(t, c)
	out, _ := s.StdoutPipe()
	if err := s.Start("trap 'echo recebi; exit 0' TERM; echo pronto; while :; do sleep 0.05; done"); err != nil {
		t.Fatal(err)
	}
	ready := make([]byte, 7)
	if _, err := io.ReadFull(out, ready); err != nil {
		t.Fatal(err)
	}
	if err := s.Signal("USR9"); err != nil { // desconhecido: ignorado
		t.Fatal(err)
	}
	if err := s.Signal(ssh.SIGTERM); err != nil {
		t.Fatal(err)
	}
	if got, _ := io.ReadAll(out); string(got) != "recebi\n" {
		t.Errorf("%q", got)
	}
}

func TestEditorLimitaOsCanais(t *testing.T) {
	c := startEditor(t, &EditorServer{}).dial(t)
	for range maxEditorChannels {
		session(t, c)
	}
	_, err := c.NewSession()
	if refused, ok := errors.AsType[*ssh.OpenChannelError](err); !ok || refused.Reason != ssh.ResourceShortage {
		t.Errorf("canal a mais: %v", err)
	}
}

// Sem conferir as variáveis, a conexão não abre: uma que foi tirada do time ainda estaria lá.
func TestEditorNaoAbreSemAsVariaveisConferidas(t *testing.T) {
	scene := startEditor(t, &EditorServer{Variables: func(context.Context) (bool, error) { return false, errors.New("disco cheio") }})
	conn, _, err := websocket.Dial(testCtx(t), scene.url, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := conn.Read(testCtx(t)); err == nil {
		t.Error("a conexão deveria cair")
	}
}

func TestSandboxQueNaoAceitaEditor(t *testing.T) {
	scene := startEditor(t, nil)
	_, resp, err := websocket.Dial(testCtx(t), scene.url, nil)
	if err == nil || resp == nil || resp.StatusCode != http.StatusConflict {
		t.Fatalf("a de antes deste recurso é recusada: %v", err)
	}
	if scene.srv.Hub().List()[0].Editor {
		t.Error("ela não diz que aceita")
	}
}

func TestTamanhoDoTerminalDoEditor(t *testing.T) {
	if s := terminalSize(0, 1<<30); int(s.Cols) != protocol.MinTerminalSize || int(s.Rows) != protocol.MaxTerminalSize {
		t.Errorf("%+v", s)
	}
}

func TestEditorRecusaPedidosInvalidos(t *testing.T) {
	c := startEditor(t, &EditorServer{}).dial(t)
	s := session(t, c)
	for _, kind := range []string{"env", "pty-req", "window-change", "signal", "exec"} {
		if ok, err := s.SendRequest(kind, true, []byte{1}); ok || err != nil {
			t.Errorf("%s malformado: %v %v", kind, ok, err)
		}
	}
	if _, _, err := c.OpenChannel("direct-tcpip", []byte{1}); err == nil {
		t.Error("porta malformada")
	}
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	addr := ln.Addr().String()
	ln.Close()
	if _, err := c.Dial("tcp", addr); err == nil {
		t.Error("nada responde na porta")
	}
	a, b := net.Pipe()
	go func() { _, _ = io.Copy(io.Discard, b) }()
	go func() { _, _ = io.WriteString(b, "GET / HTTP/1.1\r\n\r\n"); b.Close() }()
	if err := (&EditorServer{Log: discardLog}).Serve(testCtx(t), a); err == nil {
		t.Error("não era SSH")
	}
}

// quick encurta a espera pela saída, para o teste não a viver.
func quick(t *testing.T) {
	real := editorExitGrace
	t.Cleanup(func() { editorExitGrace = real })
	editorExitGrace = 50 * time.Millisecond
}

// slowly lê só depois de o programa ter acabado há várias esperas.
type slowly struct {
	once sync.Once
	n    atomic.Int64
}

func (s *slowly) Write(p []byte) (int, error) {
	s.once.Do(func() { time.Sleep(10 * editorExitGrace) })
	s.n.Add(int64(len(p)))
	return len(p), nil
}

// Quem lê devagar recebe tudo: um tar cortado com código 0 pareceria uma cópia boa.
func TestEditorNaoCortaASaidaDeQuemLeDevagar(t *testing.T) {
	quick(t)
	c := startEditor(t, &EditorServer{}).dial(t)
	const size = 2<<20 + 90_000 // a janela do canal e um pouco mais, que fica no pipe
	for name, terminal := range map[string]bool{"comando": false, "terminal": true} {
		t.Run(name, func(t *testing.T) {
			s := session(t, c)
			if terminal {
				if err := s.RequestPty("xterm", 24, 80, ssh.TerminalModes{}); err != nil {
					t.Fatal(err)
				}
			}
			var got slowly
			s.Stdout = &got
			if err := s.Run("head -c " + strconv.Itoa(size) + " /dev/zero"); err != nil || got.n.Load() != size {
				t.Errorf("chegaram %d de %d: %v", got.n.Load(), size, err)
			}
		})
	}
}

// Um processo deixado para trás segura a saída sem escrever: o comando acaba assim mesmo.
func TestEditorNaoEsperaQuemFicouParaTras(t *testing.T) {
	quick(t)
	c := startEditor(t, &EditorServer{}).dial(t)
	out, err := session(t, c).Output("sleep 600 & echo $!; exit 4")
	pid, _ := strconv.Atoi(strings.TrimSpace(string(out)))
	if pid == 0 {
		t.Fatalf("%q %v", out, err)
	}
	defer func() { _ = syscall.Kill(pid, syscall.SIGKILL) }()
	if exit, ok := errors.AsType[*ssh.ExitError](err); !ok || exit.ExitStatus() != 4 {
		t.Errorf("%v", err)
	}
}

// O que não chegou não sai com o código do sucesso.
func TestSaidaCortadaNaoEhSucesso(t *testing.T) {
	from, to := io.Pipe()
	go func() { _, _ = io.WriteString(to, "oi"); to.Close() }()
	closed, reader := net.Pipe()
	reader.Close()
	if code := follow(t.Context(), stream{closed, from}).finish(0); code != 255 {
		t.Errorf("a escrita falhou: %d", code)
	}
	ended, cancel := context.WithCancel(t.Context())
	cancel()
	silent, _ := io.Pipe()
	if code := follow(ended, stream{io.Discard, silent}).finish(0); code != 255 {
		t.Errorf("a conexão acabou: %d", code)
	}
}

func TestEditorExigeAPortaDasFerramentas(t *testing.T) {
	_, ts := startRelay(t)
	cfg := testConfig(t, ts)
	cfg.Editor = &EditorServer{}
	if cfg.Validate() == nil {
		t.Error("sem ela, o editor a alcançaria")
	}
}

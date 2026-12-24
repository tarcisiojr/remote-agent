package agentd

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/coder/websocket"
	"github.com/creack/pty"
	"golang.org/x/crypto/ssh"

	"remote-agents/internal/protocol"
)

// Este arquivo atende por SSH o editor da pessoa (ADR 0065). Não há porta em escuta: cada
// conexão é um fluxo que o Relay pediu, e quem confere a pessoa é o control plane, antes. Por
// isso o SSH não pede chave nem senha, e um programa da sandbox não tem por onde entrar.

const (
	editorHandshake = 15 * time.Second
	// maxEditorChannels é quantos comandos e portas uma conexão tem abertos ao mesmo tempo.
	maxEditorChannels = 64
)

// editorExitGrace é o silêncio que encerra a saída de um comando que já acabou, quando um filho
// ainda a segura, e quanto se espera o fim do que recebeu o aviso de que a pessoa saiu.
var editorExitGrace = 2 * time.Second

// sftpServers são os lugares do sftp-server. Sem ele, o editor não copia arquivos por SFTP.
var sftpServers = []string{"/usr/lib/openssh/sftp-server", "/usr/libexec/openssh/sftp-server", "/usr/libexec/sftp-server"}

// EditorServer é o servidor SSH do editor da pessoa. Os comandos rodam como os das sessões,
// com as mesmas variáveis, e sem a marca do agente nos commits.
type EditorServer struct {
	// Env são as variáveis que mudaram depois da partida; nil, nenhuma.
	Env *EnvFile
	// Variables confere as variáveis antes de cada conexão (Variables.BeforeSession); nil, nada.
	Variables func(ctx context.Context) (missing bool, err error)
	Log       *slog.Logger

	// blocked é a porta do acesso às ferramentas, que o editor não alcança. Vem de
	// Config.LocalPort.
	blocked int

	once   sync.Once
	config *ssh.ServerConfig
	err    error
}

// serverConfig cria a chave do servidor, que só existe na memória. Ela não prova nada à
// pessoa: quem diz com qual sandbox ela fala é a plataforma, pelo TLS.
func (e *EditorServer) serverConfig() (*ssh.ServerConfig, error) {
	e.once.Do(func() {
		_, key, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			e.err = err
			return
		}
		signer, err := ssh.NewSignerFromKey(key)
		if err != nil {
			e.err = err
			return
		}
		e.config = &ssh.ServerConfig{NoClientAuth: true, ServerVersion: "SSH-2.0-remote-agents"}
		e.config.AddHostKey(signer)
	})
	return e.config, e.err
}

// serveEditor liga o fluxo do Relay ao servidor SSH.
func (a *Agent) serveEditor(ctx context.Context, msg protocol.ControlMessage) error {
	conn, err := a.dial(ctx, "/v1/agent/streams/"+msg.StreamID, dialTimeout)
	if err != nil {
		return err
	}
	defer conn.CloseNow()
	if a.cfg.Editor == nil {
		return errors.New("esta sandbox não aceita editores")
	}
	stream := websocket.NetConn(ctx, conn, websocket.MessageBinary)
	conn.SetReadLimit(streamReadLimit) // NetConn o tira
	return a.cfg.Editor.Serve(ctx, stream)
}

// Serve atende uma conexão até ela acabar. O que ainda roda nela recebe o aviso de que o
// terminal fechou (SIGHUP). Como num sshd, o que o ignora continua: é assim que a parte do
// editor que roda aqui sobrevive a uma queda da rede.
func (e *EditorServer) Serve(ctx context.Context, stream net.Conn) error {
	config, err := e.serverConfig()
	if err != nil {
		return fmt.Errorf("criando a chave do SSH: %w", err)
	}
	if e.Variables != nil {
		if _, err := e.Variables(ctx); err != nil {
			return fmt.Errorf("conferindo as variáveis: %w", err)
		}
	}
	_ = stream.SetDeadline(time.Now().Add(editorHandshake))
	conn, channels, requests, err := ssh.NewServerConn(stream, config)
	if err != nil {
		return fmt.Errorf("abrindo o SSH: %w", err)
	}
	_ = stream.SetDeadline(time.Time{})
	ctx, cancel := context.WithCancel(ctx)
	var open sync.WaitGroup
	defer open.Wait()
	defer cancel()
	defer conn.Close()
	// Os pedidos da conexão inteira são os de abrir portas da sandbox na máquina da pessoa
	// (tcpip-forward) e os de saber se ela responde: nenhum é aceito.
	open.Go(func() { ssh.DiscardRequests(requests) })
	slots := make(chan struct{}, maxEditorChannels)
	for channel := range channels {
		select {
		case slots <- struct{}{}:
			open.Go(func() {
				defer func() { <-slots }()
				e.serveChannel(ctx, channel)
			})
		default:
			_ = channel.Reject(ssh.ResourceShortage, "canais demais nesta conexão")
		}
	}
	return nil
}

func (e *EditorServer) serveChannel(ctx context.Context, asked ssh.NewChannel) {
	switch asked.ChannelType() {
	case "session":
		channel, requests, err := asked.Accept()
		if err != nil {
			return
		}
		defer channel.Close()
		e.serveSession(ctx, channel, requests)
	case "direct-tcpip":
		e.servePort(ctx, asked)
	default:
		// Os sockets locais ficam de fora: o do agentd entrega a credencial do git.
		_ = asked.Reject(ssh.UnknownChannelType, "tipo de canal não aceito")
	}
}

// servePort liga o canal a uma porta do localhost da sandbox: é por ela que o editor fala
// com a parte dele que roda aqui. Outro endereço faria da sandbox uma ponte.
func (e *EditorServer) servePort(ctx context.Context, asked ssh.NewChannel) {
	var to struct {
		Host       string
		Port       uint32
		OriginHost string
		OriginPort uint32
	}
	if err := ssh.Unmarshal(asked.ExtraData(), &to); err != nil {
		_ = asked.Reject(ssh.ConnectionFailed, "pedido inválido")
		return
	}
	if !slices.Contains([]string{"localhost", "127.0.0.1", "::1"}, to.Host) || to.Port > 65535 || !protocol.ValidPort(int(to.Port)) || int(to.Port) == e.blocked {
		_ = asked.Reject(ssh.Prohibited, "só as portas do localhost da sandbox")
		return
	}
	local, err := dialLocal(ctx, int(to.Port))
	if err != nil {
		_ = asked.Reject(ssh.ConnectionFailed, "nada responde nesta porta")
		return
	}
	defer local.Close()
	channel, requests, err := asked.Accept()
	if err != nil {
		return
	}
	go ssh.DiscardRequests(requests)
	splice(channel, local)
}

// editorProcess é o programa de um canal.
type editorProcess struct {
	env  []string
	size *pty.Winsize // nil, sem terminal
	term *os.File
	cmd  *exec.Cmd
}

// serveSession atende um canal de comando: um programa só, com ou sem terminal. O agente de
// chaves e o X11 da pessoa são recusados, como todo pedido que não está aqui.
func (e *EditorServer) serveSession(ctx context.Context, channel ssh.Channel, requests <-chan *ssh.Request) {
	ctx, cancel := context.WithCancel(ctx)
	var running sync.WaitGroup
	defer running.Wait()
	defer cancel() // o canal acabou: o programa dele também
	p := &editorProcess{env: personEnv(os.Environ())}
	for req := range requests {
		ok := false
		switch req.Type {
		case "env":
			ok = p.setEnv(req.Payload)
		case "pty-req":
			ok = p.setTerminal(req.Payload)
		case "window-change":
			ok = p.resize(req.Payload)
		case "signal":
			ok = p.signal(req.Payload)
		case "shell", "exec", "subsystem":
			if p.cmd != nil {
				break
			}
			wait, err := e.start(ctx, p, channel, req)
			if ok = err == nil; !ok {
				e.Log.WarnContext(ctx, "comando do editor não iniciado", "tipo", req.Type, "erro", err)
				break
			}
			_ = req.Reply(true, nil)
			running.Go(func() {
				code := wait()
				_, _ = channel.SendRequest("exit-status", false, ssh.Marshal(struct{ Code uint32 }{code}))
				_ = channel.Close()
			})
			continue
		}
		if req.WantReply {
			_ = req.Reply(ok, nil)
		}
	}
}

// personEnv é o ambiente dos comandos da pessoa. Sem o que é do agentd, um commit feito aqui
// não leva a marca de uma sessão do agente.
func personEnv(environ []string) []string {
	return slices.DeleteFunc(slices.Clone(environ), func(v string) bool { return strings.HasPrefix(v, "AGENTD_") })
}

// setEnv aceita só o idioma: outra variável mudaria os programas da sandbox.
func (p *editorProcess) setEnv(payload []byte) bool {
	var v struct{ Name, Value string }
	if ssh.Unmarshal(payload, &v) != nil || v.Name != "LANG" && !strings.HasPrefix(v.Name, "LC_") || strings.ContainsRune(v.Name+v.Value, 0) || len(p.env) > 1000 {
		return false
	}
	p.env = append(p.env, v.Name+"="+v.Value)
	return true
}

func (p *editorProcess) setTerminal(payload []byte) bool {
	var t struct {
		Term                      string
		Cols, Rows, Width, Height uint32
		Modes                     string
	}
	if ssh.Unmarshal(payload, &t) != nil || strings.ContainsRune(t.Term, 0) || p.cmd != nil {
		return false
	}
	p.size = terminalSize(t.Cols, t.Rows)
	p.env = append(p.env, "TERM="+t.Term)
	return true
}

func (p *editorProcess) resize(payload []byte) bool {
	var t struct{ Cols, Rows, Width, Height uint32 }
	return p.term != nil && ssh.Unmarshal(payload, &t) == nil && pty.Setsize(p.term, terminalSize(t.Cols, t.Rows)) == nil
}

// terminalSize traz o tamanho pedido para dentro dos limites.
func terminalSize(cols, rows uint32) *pty.Winsize {
	within := func(v uint32) uint16 { return uint16(min(max(v, protocol.MinTerminalSize), protocol.MaxTerminalSize)) }
	return &pty.Winsize{Cols: within(cols), Rows: within(rows)}
}

var editorSignals = map[string]syscall.Signal{
	"HUP": syscall.SIGHUP, "INT": syscall.SIGINT, "KILL": syscall.SIGKILL, "QUIT": syscall.SIGQUIT, "TERM": syscall.SIGTERM,
}

func (p *editorProcess) signal(payload []byte) bool {
	var s struct{ Name string }
	sig, ok := syscall.Signal(0), ssh.Unmarshal(payload, &s) == nil
	if ok {
		sig, ok = editorSignals[s.Name]
	}
	return ok && p.cmd != nil && p.cmd.Process.Signal(sig) == nil
}

// start abre o programa pedido. wait espera ele acabar e devolve o código de saída.
func (e *EditorServer) start(ctx context.Context, p *editorProcess, channel ssh.Channel, req *ssh.Request) (wait func() uint32, err error) {
	argv, err := e.command(req)
	if err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.Env, cmd.WaitDelay = p.env, editorExitGrace  // depois do aviso, o programa principal é encerrado
	if cmd.Dir, err = os.UserHomeDir(); err != nil { // é de onde o SSH começa, e o scp conta com isso
		return nil, err
	}
	// O grupo inteiro recebe o aviso, como quando um terminal fecha.
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGHUP) }
	if p.size != nil {
		return p.startTerminal(ctx, cmd, channel)
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	// A saída não passa por cmd: Wait a cortaria num prazo fixo, com a pessoa ainda lendo.
	out, toOut, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	errs, toErrs, err := os.Pipe()
	if err != nil {
		return nil, errors.Join(err, out.Close(), toOut.Close())
	}
	cmd.Stdout, cmd.Stderr = toOut, toErrs
	discard := func() { _, _, _, _ = out.Close(), errs.Close(), toOut.Close(), toErrs.Close() }
	// Fora de cmd.Stdin: Wait esperaria a pessoa fechar a entrada.
	stdin, err := cmd.StdinPipe()
	if err == nil {
		err = cmd.Start()
	}
	if err != nil {
		discard()
		return nil, err
	}
	_, _ = toOut.Close(), toErrs.Close() // agora são só do programa
	p.cmd = cmd
	go func() {
		_, _ = io.Copy(stdin, channel)
		_ = stdin.Close()
	}()
	output := follow(ctx, stream{channel, out}, stream{channel.Stderr(), errs})
	return func() uint32 { return output.finish(editorExit(cmd)) }, nil
}

func (p *editorProcess) startTerminal(ctx context.Context, cmd *exec.Cmd, channel ssh.Channel) (wait func() uint32, err error) {
	term, err := pty.StartWithSize(cmd, p.size)
	if err != nil {
		return nil, err
	}
	p.cmd, p.term = cmd, term
	go func() { _, _ = io.Copy(term, channel) }()
	output := follow(ctx, stream{channel, term})
	return func() uint32 { return output.finish(editorExit(cmd)) }, nil
}

// editorExit espera o programa e devolve o código dele; 255 é o de quem não saiu sozinho.
func editorExit(cmd *exec.Cmd) uint32 {
	_ = cmd.Wait() // o erro repete o que ProcessState diz
	if code := cmd.ProcessState.ExitCode(); code >= 0 {
		return uint32(code)
	}
	return 255
}

// command é o programa de um pedido.
func (e *EditorServer) command(req *ssh.Request) ([]string, error) {
	line := "exec bash"
	if req.Type != "shell" {
		var asked struct{ Text string }
		if err := ssh.Unmarshal(req.Payload, &asked); err != nil {
			return nil, err
		}
		if line = asked.Text; req.Type == "subsystem" {
			return sftpCommand(line)
		}
	}
	if e.Env != nil {
		line = e.Env.Load(line)
	}
	return []string{"bash", "-lc", line}, nil
}

func sftpCommand(name string) ([]string, error) {
	if name != "sftp" {
		return nil, fmt.Errorf("subsistema %q não aceito", name)
	}
	for _, path := range sftpServers {
		if _, err := os.Stat(path); err == nil {
			return []string{path}, nil
		}
	}
	return nil, errors.New("a imagem da sandbox não tem o sftp-server")
}

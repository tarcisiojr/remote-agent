// Package editorcli é o programa ra-editor, que liga o editor da máquina da pessoa a uma
// sandbox dela, por SSH (docs/operations/editor.md). Ele roda na máquina dela, e nada do
// control plane entra aqui.
//
// A credencial fica em ~/.config/remote-agents/editor, num arquivo que só a pessoa lê. Ela
// abre uma sandbox só e vence em horas.
package editorcli

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"
	"unicode"

	"github.com/coder/websocket"
)

const (
	usage = `uso:
  ra-editor connect ENDEREÇO   liga esta máquina a uma sandbox, com o código da página da sessão
  ra-editor list               mostra os acessos desta máquina
  ra-editor disconnect NOME    encerra um acesso
  ra-editor version            mostra a versão`

	callTimeout = 30 * time.Second
	// maxReply é o maior corpo de resposta que se lê, e maxFrame, o maior quadro.
	maxReply = 64 << 10
	maxFrame = 1 << 20
)

// App é o programa, com a entrada e a saída que os testes trocam.
type App struct {
	version  string
	in       io.Reader
	out, err io.Writer
	store    store
	exe      string // o caminho deste programa, para o ssh chamá-lo
	now      func() time.Time
	client   *http.Client
}

// New cria o programa. home é a pasta da pessoa, e exe, o caminho do programa, que o ssh chama.
func New(home, exe, version string) *App {
	return &App{version: version, in: os.Stdin, out: os.Stdout, err: os.Stderr, store: store{home: home}, exe: exe, now: time.Now, client: &http.Client{
		// Um redirecionamento levaria a credencial para outro lugar.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

// Run atende a linha de comando.
func (a *App) Run(ctx context.Context, args []string) error {
	switch {
	case len(args) == 2 && args[0] == "connect":
		return a.connect(ctx, args[1])
	case len(args) == 1 && args[0] == "list":
		return a.list()
	case len(args) == 2 && args[0] == "disconnect":
		return a.disconnect(ctx, args[1])
	case len(args) == 2 && args[0] == "proxy":
		return a.proxy(ctx, args[1])
	case len(args) == 1 && args[0] == "proxy": // o ssh, num nome que não tem acesso aqui
		return errors.New("não há acesso a esta sandbox nesta máquina, ou ele acabou.\nCrie outro código na página da sessão e rode: ra-editor connect ENDEREÇO")
	case len(args) == 1 && args[0] == "version":
		fmt.Fprintln(a.out, a.version)
		return nil
	}
	return errors.New(usage)
}

// platformURL confere o endereço: fora desta máquina, só com TLS, que é o que diz com quem se
// fala e protege a credencial.
func platformURL(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.User != nil {
		return "", errors.New("endereço inválido; use o da plataforma, como https://agentes.example.com")
	}
	host := u.Hostname()
	ip := net.ParseIP(host)
	// Um nome.localhost poderia ir ao DNS ou a um proxy, com a credencial aberta.
	local := host == "localhost" || ip != nil && ip.IsLoopback()
	if u.Scheme != "https" && (u.Scheme != "http" || !local) {
		return "", errors.New("o endereço da plataforma precisa ser https://")
	}
	return u.Scheme + "://" + u.Host, nil
}

func (a *App) connect(ctx context.Context, raw string) error {
	platform, err := platformURL(raw)
	if err != nil {
		return err
	}
	if err := a.store.prepare(a.exe); err != nil {
		return fmt.Errorf("sem poder gravar nesta máquina, o código não foi usado: %w", err)
	}
	code, err := a.readCode(ctx)
	if err != nil {
		return err
	}
	var got struct {
		Token, SandboxID string
		ExpiresAt        time.Time
	}
	body := map[string]string{"code": code, "device": runtime.GOOS + "/" + runtime.GOARCH}
	if err := a.call(ctx, http.MethodPost, platform, "", body, &got); err != nil {
		return err
	}
	name := "ra-" + got.SandboxID
	if !validName(name) || got.Token == "" {
		return errors.New("a plataforma respondeu algo que este programa não entende; baixe a versão atual dele")
	}
	if err := a.store.put(access{Name: name, URL: platform, Token: got.Token, ExpiresAt: got.ExpiresAt}, a.exe); err != nil {
		// Ninguém mais tem a credencial: ela não fica valendo na plataforma.
		return errors.Join(err, a.call(ctx, http.MethodDelete, platform, got.Token, nil, nil))
	}
	if err := a.checkConfig(ctx, name); err != nil {
		return err
	}
	fmt.Fprintf(a.out, "Pronto. Até %s, abra no editor o host SSH %s\n\n  VS Code   code --remote ssh-remote+%s /home/dev/workspace\n  Zed       zed ssh://%s/home/dev/workspace\n  Terminal  ssh %s\n",
		got.ExpiresAt.Local().Format("02/01 15:04"), name, name, name, name)
	return nil
}

// readCode pede o código sem mostrá-lo. Ele nunca vem como argumento: ficaria no histórico do
// shell e na lista de processos.
func (a *App) readCode(ctx context.Context) (string, error) {
	fmt.Fprint(a.err, "Código da página da sessão: ")
	defer hideTyping(a.in)()
	type answer struct {
		line string
		err  error
	}
	read := make(chan answer, 1)
	go func() {
		line, err := bufio.NewReader(io.LimitReader(a.in, 1024)).ReadString('\n')
		read <- answer{line, err}
	}()
	select {
	case <-ctx.Done():
		return "", errors.New("cancelado")
	case got := <-read:
		fmt.Fprintln(a.err)
		if code := strings.TrimSpace(got.line); code != "" {
			return code, nil
		}
		return "", errors.New("nenhum código; crie um na página da sessão, em Abrir no editor")
	}
}

// hideTyping desliga o eco, se a entrada é um terminal, e devolve quem o religa.
func hideTyping(in io.Reader) func() {
	tty, ok := in.(*os.File)
	if !ok {
		return func() {}
	}
	set := func(mode string) error {
		cmd := exec.Command("stty", mode)
		cmd.Stdin = tty
		return cmd.Run()
	}
	if set("-echo") != nil {
		return func() {}
	}
	return func() { _ = set("echo") }
}

// refusal é a resposta da plataforma que não é a esperada.
type refusal struct {
	status  int
	message string
}

func (e *refusal) Error() string { return e.message }

func newRefusal(resp *http.Response) error {
	var body struct{ Error struct{ Message string } }
	data, _ := io.ReadAll(io.LimitReader(resp.Body, maxReply))
	if json.Unmarshal(data, &body) != nil || body.Error.Message == "" {
		return &refusal{resp.StatusCode, fmt.Sprintf("a plataforma respondeu %d; confira o endereço", resp.StatusCode)}
	}
	return &refusal{resp.StatusCode, printable(body.Error.Message)}
}

// printable tira o que mexeria no terminal de quem lê.
func printable(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsPrint(r) {
			return r
		}
		return ' '
	}, s)
}

func (a *App) call(ctx context.Context, method, platform, token string, in, out any) error {
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	body, err := json.Marshal(in)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, method, platform+"/api/v1/editor/access", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := a.client.Do(req)
	if err != nil {
		return fmt.Errorf("sem resposta da plataforma: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		return newRefusal(resp)
	}
	if out == nil {
		return nil
	}
	return json.NewDecoder(io.LimitReader(resp.Body, maxReply)).Decode(out)
}

func (a *App) list() error {
	all, bad := a.store.all()
	for _, err := range bad {
		fmt.Fprintln(a.err, "ra-editor:", err)
	}
	if len(all)+len(bad) == 0 {
		fmt.Fprintln(a.out, "Nenhum acesso nesta máquina.")
	}
	for _, one := range all {
		state := "vale até " + one.ExpiresAt.Local().Format("02/01 15:04")
		if !a.now().Before(one.ExpiresAt) {
			state = "venceu"
		}
		fmt.Fprintf(a.out, "%s  %s  %s\n", one.Name, one.URL, state)
	}
	return nil
}

// disconnect encerra o acesso na plataforma e o esquece aqui. Sem resposta, ele fica: a pessoa
// precisa saber que ainda vale.
func (a *App) disconnect(ctx context.Context, name string) error {
	one, err := a.store.get(name)
	if err != nil {
		return err
	}
	err = a.call(ctx, http.MethodDelete, one.URL, one.Token, nil, nil)
	if err != nil && !ended(err) {
		return fmt.Errorf("o acesso continua valendo: %w", err)
	}
	return a.store.remove(one, a.exe)
}

// ended diz se a plataforma não reconhece mais a credencial.
func ended(err error) bool {
	r, ok := errors.AsType[*refusal](err)
	return ok && r.status == http.StatusUnauthorized
}

// proxy leva o SSH da entrada e da saída padrão até a sandbox. Não tenta de novo: quem decide
// é o editor, e uma credencial que acabou não volta.
func (a *App) proxy(ctx context.Context, name string) error {
	one, err := a.store.get(name)
	if err != nil {
		return err
	}
	again := "\nCrie outro código na página da sessão e rode: ra-editor connect " + one.URL
	if !a.now().Before(one.ExpiresAt) {
		return errors.Join(errors.New("o acesso venceu."+again), a.store.remove(one, a.exe))
	}
	if err := a.checkConfig(ctx, name); err != nil { // ela pode ter mudado desde o connect
		return err
	}
	dial, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	conn, resp, err := websocket.Dial(dial, strings.Replace(one.URL, "http", "ws", 1)+"/api/v1/editor/connect", &websocket.DialOptions{
		HTTPClient: a.client, HTTPHeader: http.Header{"Authorization": {"Bearer " + one.Token}},
	})
	if err != nil {
		if resp == nil || resp.StatusCode < http.StatusBadRequest {
			return fmt.Errorf("sem resposta da plataforma: %w", err)
		}
		if err = newRefusal(resp); ended(err) {
			return errors.Join(errors.New(err.Error()+again), a.store.remove(one, a.exe))
		}
		return err
	}
	defer conn.CloseNow()
	stream := websocket.NetConn(ctx, conn, websocket.MessageBinary)
	conn.SetReadLimit(maxFrame) // NetConn o tira
	go func() {
		_, _ = io.Copy(stream, a.in)
		_ = conn.Close(websocket.StatusNormalClosure, "") // o ssh saiu
	}()
	_, err = io.Copy(a.out, stream)
	if closed, ok := errors.AsType[websocket.CloseError](err); ok && closed.Code == websocket.StatusPolicyViolation {
		return errors.New(printable(closed.Reason) + "." + again)
	}
	return nil
}

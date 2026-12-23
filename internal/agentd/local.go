package agentd

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httputil"
	"os"
	"path/filepath"
	"strings"
	"time"

	"remote-agents/internal/protocol"
	"remote-agents/internal/tlsconf"
)

// O token muda enquanto as sessões estão abertas, e um processo não vê o ambiente
// mudar. Por isso ninguém na sandbox guarda o token: as ferramentas da plataforma
// passam pelo agentd, que põe o de agora, e o git o pede a cada uso.

const (
	localMCPPath = "/mcp"
	// LocalHeader traz a chave do acesso local. Uma página aberta no navegador não
	// consegue enviá-lo a outro endereço sem permissão, que nunca é dada.
	LocalHeader = "X-Remote-Agents-Local"
	// CredentialCommand é o subcomando do agentd que o git chama.
	CredentialCommand = "credential"
	localDialTimeout  = 5 * time.Second
	maxLocalToken     = 4 << 10
)

// LocalAccess atende, dentro da sandbox, as ferramentas da plataforma e o git.
type LocalAccess struct {
	RelayURL string
	RelayCA  string
	Identity *Identity
	// Socket é onde o git pede o token. Só o usuário da sandbox o abre.
	Socket string
	Log    *slog.Logger

	port   int
	key    string
	closes []io.Closer
}

// Start abre os dois. Eles duram até Close, e não até o sinal de parada: o WIP
// sai depois dele, pelo git.
func (l *LocalAccess) Start() error {
	return errors.Join(l.startTools(), l.startCredential())
}

// Close encerra o acesso local.
func (l *LocalAccess) Close() {
	for _, c := range l.closes {
		_ = c.Close()
	}
}

// Port é a porta das ferramentas, que o preview não abre; zero sem elas.
func (l *LocalAccess) Port() int { return l.port }

// MCP é o endereço das ferramentas e os cabeçalhos que elas exigem.
func (l *LocalAccess) MCP() (string, map[string]string) {
	return fmt.Sprintf("http://127.0.0.1:%d%s", l.port, localMCPPath), map[string]string{LocalHeader: l.key}
}

func (l *LocalAccess) startTools() error {
	target, err := relayHTTPURL(l.RelayURL)
	if err != nil {
		return err
	}
	transport, err := tlsconf.Transport(l.RelayCA)
	if err != nil {
		return err
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return fmt.Errorf("abrindo o acesso às ferramentas: %w", err)
	}
	l.port, l.key = listener.Addr().(*net.TCPAddr).Port, rand.Text()
	proxy := &httputil.ReverseProxy{
		Transport:     transport,
		FlushInterval: -1,
		Rewrite: func(r *httputil.ProxyRequest) {
			r.Out.URL.Path, r.Out.URL.RawPath, r.Out.URL.RawQuery = protocol.AgentMCPPath, "", ""
			if id, ok := localServer(r.In.URL.Path); ok {
				r.Out.URL.Path = protocol.AgentMCPServersPath + id
			}
			r.SetURL(target)
			r.Out.Header.Del(LocalHeader)
			r.Out.Header.Del("Cookie")
			r.Out.Header.Set("Authorization", "Bearer "+l.Identity.Token())
		},
		ModifyResponse: func(resp *http.Response) error {
			if resp.StatusCode == http.StatusUnauthorized {
				l.Identity.Refused()
			}
			return nil
		},
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, err error) {
			l.Log.Warn("ferramentas da plataforma sem resposta", "erro", err)
			http.Error(w, "a plataforma não respondeu", http.StatusBadGateway)
		},
	}
	server := &http.Server{Handler: l.guard(proxy), ReadHeaderTimeout: 10 * time.Second}
	l.closes = append(l.closes, server)
	go l.serve("ferramentas", func() error { return server.Serve(listener) })
	return nil
}

// guard só deixa passar quem está na sandbox e tem a chave. O Host precisa ser o
// endereço local: um site que aponta o próprio nome para 127.0.0.1 não passa.
func (l *LocalAccess) guard(next http.Handler) http.Handler {
	host := fmt.Sprintf("127.0.0.1:%d", l.port)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := []byte(r.Header.Get(LocalHeader))
		if r.Host != host || r.Header.Get("Origin") != "" || subtle.ConstantTimeCompare(key, []byte(l.key)) != 1 {
			http.Error(w, "acesso recusado", http.StatusForbidden)
			return
		}
		if _, server := localServer(r.URL.Path); r.URL.Path != localMCPPath && !server {
			http.NotFound(w, r)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// localServer é o id do servidor MCP do cadastro que o caminho pede.
func localServer(path string) (id string, ok bool) {
	id, ok = strings.CutPrefix(path, localMCPPath+"/")
	return id, ok && protocol.ValidID(id)
}

func (l *LocalAccess) startCredential() error {
	if err := os.MkdirAll(filepath.Dir(l.Socket), 0o700); err != nil {
		return err
	}
	// O de uma execução anterior, que ninguém atende mais.
	if err := os.Remove(l.Socket); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	listener, err := net.Listen("unix", l.Socket)
	if err != nil {
		return fmt.Errorf("abrindo o acesso do git: %w", err)
	}
	l.closes = append(l.closes, listener)
	if err := os.Chmod(l.Socket, 0o600); err != nil {
		return err
	}
	go l.serve("git", func() error {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return err
			}
			_ = conn.SetDeadline(time.Now().Add(localDialTimeout))
			_, _ = io.WriteString(conn, l.Identity.Token())
			_ = conn.Close()
		}
	})
	return nil
}

func (l *LocalAccess) serve(what string, run func() error) {
	if err := run(); err != nil && !errors.Is(err, http.ErrServerClosed) && !errors.Is(err, net.ErrClosed) {
		l.Log.Error("acesso local encerrado", "de", what, "erro", err)
	}
}

// RunCredential responde ao git, que chama "agentd credential <socket> get". As
// outras operações são para guardar a credencial, e não há o que guardar. O
// usuário diz de qual sessão do agente vem a chamada, para o registro do push.
func RunCredential(socket, operation, session string, out io.Writer) error {
	if operation != "get" {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), localDialTimeout)
	defer cancel()
	conn, err := (&net.Dialer{}).DialContext(ctx, "unix", socket)
	if err != nil {
		return fmt.Errorf("o agentd não respondeu: %w", err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(localDialTimeout))
	token, err := io.ReadAll(io.LimitReader(conn, maxLocalToken))
	if err != nil {
		return err
	}
	user := "sandbox"
	if protocol.ValidID(session) {
		user = protocol.GitSessionPrefix + session
	}
	_, err = fmt.Fprintf(out, "username=%s\npassword=%s\n", user, token)
	return err
}

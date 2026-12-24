// Package relayclient fala com o Relay em nome do control plane: consulta o
// estado ao vivo das sandboxes e repassa terminais, comandos de sessão e anexos.
package relayclient

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/logging"
	"remote-agents/internal/protocol"
	"remote-agents/internal/standby"
	"remote-agents/internal/tlsconf"
)

// Client acessa a API interna do Relay com o token do control plane.
type Client struct {
	base   *url.URL
	token  string
	client *http.Client // sem limite de tempo: cada chamada define o seu
	proxy  *httputil.ReverseProxy

	mu sync.Mutex
	to *destination
}

// destination é para onde vão as conexões e quais estão abertas.
type destination struct {
	addr  string // vazio é o de base
	conns standby.Guard
}

// Redirect corta as conexões abertas com o Relay e leva as novas a addr (IP e porta); vazio,
// ao endereço de sempre. O certificado continua conferido pelo nome. As telas abertas caem e
// reconectam no Relay que assumiu, em vez de esperar pelo que sumiu.
func (c *Client) Redirect(addr string) {
	c.mu.Lock()
	old := c.to
	c.to = &destination{addr: addr}
	c.mu.Unlock()
	old.conns.Cut()
}

func (c *Client) through(next standby.Dial) standby.Dial {
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		c.mu.Lock()
		to := c.to
		c.mu.Unlock()
		return to.conns.Dial(next)(ctx, network, cmp.Or(to.addr, addr))
	}
}

// New cria o cliente para o Relay em base (ex.: https://relay:8080). caPEM é a
// CA do Relay; vazio usa as CAs do sistema.
func New(base, token, caPEM string) (*Client, error) {
	u, err := url.Parse(strings.TrimRight(base, "/"))
	if err != nil || u.Scheme == "" || u.Host == "" {
		return nil, fmt.Errorf("URL do Relay inválida: %q", base)
	}
	tr, err := tlsconf.Transport(caPEM)
	if err != nil {
		return nil, err
	}
	c := &Client{base: u, token: token, client: &http.Client{Transport: tr}, to: &destination{}}
	tr.DialContext = c.through(tr.DialContext)
	c.proxy = &httputil.ReverseProxy{
		Transport: tr,
		Rewrite: func(r *httputil.ProxyRequest) {
			r.SetURL(u)
			// A UI chama /api/v1/...; o Relay atende em /v1/...
			r.Out.URL.Path = strings.TrimPrefix(r.In.URL.Path, "/api")
			r.Out.URL.RawPath = ""
			r.Out.Header.Set("Authorization", "Bearer "+token)
			r.Out.Header.Del("Cookie")
			logging.Propagate(r.In.Context(), r.Out.Header)
		},
		// Terminais são fluxos longos: repassa cada frame sem buffer.
		FlushInterval: -1,
	}
	return c, nil
}

// List devolve as sandboxes conectadas ao Relay.
func (c *Client) List(ctx context.Context) ([]cp.LiveSandbox, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base.String()+"/v1/sandboxes", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	resp, err := c.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("consultando o Relay: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("o Relay respondeu %d", resp.StatusCode)
	}
	var body struct {
		Items []cp.LiveSandbox `json:"items"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return nil, err
	}
	return body.Items, nil
}

// call faz uma requisição JSON autenticada à API do Relay.
func (c *Client) call(ctx context.Context, method, path string, body, out any) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			return err
		}
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base.String()+path, &buf)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	logging.Propagate(ctx, req.Header)
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.client.Do(req)
	if err != nil {
		return fmt.Errorf("falando com o Relay: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return statusError(resp)
	}
	if out != nil {
		return json.NewDecoder(resp.Body).Decode(out)
	}
	return nil
}

func statusError(resp *http.Response) error {
	var e struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&e)
	return &StatusError{Status: resp.StatusCode, Code: e.Error.Code, Message: e.Error.Message}
}

// CreateSession abre na sandbox uma sessão com o agente e o comando informados. Se
// outro agente tem o mesmo comando, exige um agentd que saiba separá-los. trailers
// são as linhas dos commits dela.
func (c *Client) CreateSession(ctx context.Context, sandboxID, name string, launch cp.AgentLaunch, trailers []string) (string, error) {
	var out struct {
		Name string `json:"name"`
	}
	body := map[string]any{"name": name, "command": launch.Command, "agent": launch.Agent, "trailers": trailers}
	if launch.Ambiguous {
		body["requires"] = []string{protocol.FeatureSessionAgent}
	}
	err := c.call(ctx, http.MethodPost, "/v1/sandboxes/"+url.PathEscape(sandboxID)+"/sessions", body, &out)
	var refused *StatusError
	if errors.As(err, &refused) && refused.Code == "sandbox_outdated" {
		return "", cp.ErrSandboxOutdated
	}
	return out.Name, err
}

// SendInput digita o texto na sessão (seguido de Enter).
func (c *Client) SendInput(ctx context.Context, sandboxID, session, text string) error {
	path := "/v1/sandboxes/" + url.PathEscape(sandboxID) + "/sessions/" + url.PathEscape(session) + "/input"
	return c.call(ctx, http.MethodPost, path, map[string]string{"text": text}, nil)
}

// SuggestInput digita na sessão um texto que o dono aceitou; ver cp.Typist.
func (c *Client) SuggestInput(ctx context.Context, sandboxID, session string, born time.Time, text string, lineEmpty bool) (cp.SuggestionDelivery, error) {
	var out struct {
		Delivery cp.SuggestionDelivery `json:"delivery"`
	}
	path := "/v1/sandboxes/" + url.PathEscape(sandboxID) + "/sessions/" + url.PathEscape(session) + "/suggest"
	err := c.call(ctx, http.MethodPost, path, map[string]any{"createdAt": born, "text": text, "lineEmpty": lineEmpty}, &out)
	if refused, ok := errors.AsType[*StatusError](err); ok {
		switch refused.Code {
		case protocol.ErrCodeAgentBusy, protocol.ErrCodeAgentWaiting, protocol.ErrCodeAgentUnknown, protocol.ErrCodeDraft, protocol.ErrCodeSessionNotFound:
			return "", &cp.NotTypedError{Code: refused.Code}
		case "sandbox_outdated", "sandbox_not_found": // o Relay nem chegou a pedir
			return "", &cp.NotTypedError{Code: protocol.ErrCodeAgentUnknown}
		}
	}
	return out.Delivery, err
}

// SetEnv grava a variável da pessoa na sandbox ligada.
func (c *Client) SetEnv(ctx context.Context, sandboxID, name, value string) error {
	return c.call(ctx, http.MethodPut, envPath(sandboxID, name), map[string]string{"value": value}, nil)
}

// UnsetEnv apaga a variável da sandbox ligada.
func (c *Client) UnsetEnv(ctx context.Context, sandboxID, name string) error {
	return c.call(ctx, http.MethodDelete, envPath(sandboxID, name), nil, nil)
}

// RefreshEnv pede à sandbox que busque as variáveis de agora.
func (c *Client) RefreshEnv(ctx context.Context, sandboxID string) error {
	err := c.call(ctx, http.MethodPost, "/v1/sandboxes/"+url.PathEscape(sandboxID)+"/variables", nil, nil)
	if refused, ok := errors.AsType[*StatusError](err); ok && refused.Code == "sandbox_outdated" {
		return cp.ErrVariablesOutdated
	}
	return err
}

// NoteSession anota na sessão uma pergunta do agente ou a variável que ela espera.
func (c *Client) NoteSession(ctx context.Context, sandboxID, session, text, want string) error {
	path := "/v1/sandboxes/" + url.PathEscape(sandboxID) + "/sessions/" + url.PathEscape(session) + "/notes"
	return c.call(ctx, http.MethodPost, path, map[string]string{"text": text, "want": want}, nil)
}

// Revoke recusa os tokens que a sandbox recebeu até before e fecha as conexões dela.
func (c *Client) Revoke(ctx context.Context, sandboxID string, before time.Time) error {
	return c.call(ctx, http.MethodPost, "/v1/sandboxes/"+url.PathEscape(sandboxID)+"/revoke", map[string]int64{"before": before.UnixMilli()}, nil)
}

// ApplyProfile pede à sandbox que busque e aplique o perfil de agora.
func (c *Client) ApplyProfile(ctx context.Context, sandboxID string) error {
	return c.call(ctx, http.MethodPost, "/v1/sandboxes/"+url.PathEscape(sandboxID)+"/profile", nil, nil)
}

// Workspace pergunta à sandbox o que mudou: o resumo (path vazio) ou o diff
// do arquivo. out recebe o JSON do agentd.
func (c *Client) Workspace(ctx context.Context, sandboxID, path string, out any) error {
	return c.call(ctx, http.MethodGet, "/v1/sandboxes/"+url.PathEscape(sandboxID)+"/workspace?path="+url.QueryEscape(path), nil, out)
}

// Attachments lista os anexos da sessão nascida em born; ver cp.AttachmentSource.
func (c *Client) Attachments(ctx context.Context, sandboxID, session string, born time.Time) ([]protocol.Attachment, error) {
	var out []protocol.Attachment
	err := c.call(ctx, http.MethodGet, attachmentsPath(sandboxID, session, "", born), nil, &out)
	return out, attachmentError(err)
}

// OpenAttachment abre um deles. Quem recebe fecha o Body; cancelar ctx o interrompe.
func (c *Client) OpenAttachment(ctx context.Context, sandboxID, session string, born time.Time, id string) (cp.AttachmentFile, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base.String()+attachmentsPath(sandboxID, session, "/"+url.PathEscape(id), born), nil)
	if err != nil {
		return cp.AttachmentFile{}, err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	logging.Propagate(ctx, req.Header)
	resp, err := c.client.Do(req)
	if err != nil {
		return cp.AttachmentFile{}, fmt.Errorf("falando com o Relay: %w", err)
	}
	if resp.StatusCode != http.StatusOK || resp.ContentLength < 0 {
		defer resp.Body.Close()
		return cp.AttachmentFile{}, attachmentError(statusError(resp))
	}
	return cp.AttachmentFile{Body: resp.Body, Size: resp.ContentLength}, nil
}

func attachmentsPath(sandboxID, session, file string, born time.Time) string {
	return "/v1/sandboxes/" + url.PathEscape(sandboxID) + "/sessions/" + url.PathEscape(session) + "/attachments" + file +
		"?born=" + url.QueryEscape(born.UTC().Format(time.RFC3339Nano))
}

func attachmentError(err error) error {
	if refused, ok := errors.AsType[*StatusError](err); ok {
		switch refused.Code {
		case "sandbox_outdated":
			return cp.ErrSandboxOutdated
		case "attachment_not_found":
			return fmt.Errorf("%w: anexo", cp.ErrNotFound)
		}
	}
	return err
}

// Browser pede uma ação no navegador da sandbox; ver cp.BrowserDriver.
func (c *Client) Browser(ctx context.Context, sandboxID, session string, req protocol.BrowserRequest) (protocol.BrowserReply, error) {
	var out protocol.BrowserReply
	path := "/v1/sandboxes/" + url.PathEscape(sandboxID) + "/browser?session=" + url.QueryEscape(session)
	err := c.call(ctx, http.MethodPost, path, req, &out)
	if refused, ok := errors.AsType[*StatusError](err); ok {
		switch refused.Code {
		case protocol.ErrCodeBrowser, protocol.ErrCodeBrowserMemory, "invalid_request":
			return out, &cp.BrowserError{Message: refused.Message}
		case "sandbox_outdated":
			return out, cp.ErrNoBrowser
		case "agent_timeout":
			return out, &cp.BrowserError{Message: "o navegador não respondeu a tempo; tente de novo"}
		}
	}
	return out, err
}

func envPath(sandboxID, name string) string {
	return "/v1/sandboxes/" + url.PathEscape(sandboxID) + "/env/" + url.PathEscape(name)
}

// ServeHTTP repassa a requisição (inclusive WebSocket) ao Relay.
// Quem chama deve ter autenticado o usuário e conferido a posse da sandbox.
func (c *Client) ServeHTTP(w http.ResponseWriter, r *http.Request) { c.proxy.ServeHTTP(w, r) }

// Watch abre a tela de uma sessão, só para ver. A recusa do Relay vem como
// *StatusError, com a mensagem dele.
func (c *Client) Watch(ctx context.Context, sandboxID, session string) (*websocket.Conn, error) {
	return c.screen(ctx, sandboxID, session, "watch", nil)
}

// Drive abre a tela de uma sessão para driver a conduzir: os frames binários que ela
// recebe são teclas. O Relay a fecha com protocol.StatusOwnerTyped ou StatusOwnerLeft
// quando o dono digita ou sai. As recusas são as de Watch.
func (c *Client) Drive(ctx context.Context, sandboxID, session, control, driver string) (*websocket.Conn, error) {
	return c.screen(ctx, sandboxID, session, "drive", url.Values{"driver": {driver}, "control": {control}})
}

func (c *Client) screen(ctx context.Context, sandboxID, session, channel string, query url.Values) (*websocket.Conn, error) {
	conn, resp, err := c.dial(ctx, fmt.Sprintf("/v1/sandboxes/%s/sessions/%s/%s", url.PathEscape(sandboxID), url.PathEscape(session), channel), query)
	if err != nil {
		if resp != nil && resp.StatusCode >= http.StatusBadRequest {
			return nil, statusError(resp)
		}
		return nil, fmt.Errorf("abrindo a tela da sessão: %w", err)
	}
	conn.SetReadLimit(watchReadLimit)
	return conn, nil
}

// watchReadLimit é o maior frame da tela: o mesmo limite do Relay.
const watchReadLimit = 1 << 20

func (c *Client) dial(ctx context.Context, path string, query url.Values) (*websocket.Conn, *http.Response, error) {
	u := *c.base
	u.Scheme = strings.Replace(u.Scheme, "http", "ws", 1)
	u = *u.JoinPath(path)
	u.RawQuery = query.Encode()
	header := http.Header{"Authorization": {"Bearer " + c.token}}
	logging.Propagate(ctx, header)
	return websocket.Dial(ctx, u.String(), &websocket.DialOptions{HTTPClient: c.client, HTTPHeader: header})
}

// Editor abre um fluxo com o servidor SSH da sandbox. cp.ErrEditorOutdated é a que não o tem.
func (c *Client) Editor(ctx context.Context, sandboxID string) (*websocket.Conn, error) {
	conn, resp, err := c.dial(ctx, "/v1/sandboxes/"+url.PathEscape(sandboxID)+"/editor", nil)
	if err == nil {
		return conn, nil
	}
	if resp == nil || resp.StatusCode < http.StatusBadRequest {
		return nil, fmt.Errorf("abrindo o editor da sandbox: %w", err)
	}
	refused := statusError(resp)
	if status, ok := errors.AsType[*StatusError](refused); ok && status.Code == "sandbox_outdated" {
		return nil, cp.ErrEditorOutdated
	}
	return nil, refused
}

// DialPort abre uma conexão com a porta TCP da sandbox, pelo Relay e pelo
// agentd. É o que o proxy de preview usa no lugar de uma conexão de rede.
func (c *Client) DialPort(ctx context.Context, sandboxID string, port int) (net.Conn, error) {
	conn, _, err := c.dial(ctx, fmt.Sprintf("/v1/sandboxes/%s/ports/%d", url.PathEscape(sandboxID), port), nil)
	if err != nil {
		return nil, fmt.Errorf("abrindo a porta %d da sandbox: %w", port, err)
	}
	conn.SetReadLimit(-1)
	// O contexto da conexão é o da própria conexão: o de ctx acaba no fim da discagem.
	return websocket.NetConn(context.Background(), conn, websocket.MessageBinary), nil
}

// StatusError é a recusa do Relay, com o status HTTP dela.
type StatusError struct {
	Status  int
	Code    string
	Message string
}

func (e *StatusError) Error() string {
	return fmt.Sprintf("o Relay respondeu %d: %s", e.Status, e.Message)
}

// HTTPStatus é o status da resposta do Relay. Serve também a quem não pode
// registrar Message, que pode vir da sandbox.
func (e *StatusError) HTTPStatus() int { return e.Status }

// ErrorCode é o código da resposta do Relay, com a mesma ressalva.
func (e *StatusError) ErrorCode() string { return e.Code }

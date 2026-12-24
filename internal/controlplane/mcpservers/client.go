package mcpservers

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/mcpauth"
	"remote-agents/internal/controlplane/outbound"
	"remote-agents/internal/standby"
)

// Reason é por que um servidor não atendeu, numa lista fixa: o que ele respondeu nunca é
// repetido a quem o cadastra, ou o botão Testar leria a rede de dentro.
type Reason string

// Motivos.
const (
	ReasonNetwork  Reason = "network" // o destino não está liberado na rede
	ReasonAddress  Reason = "address" // o nome não existe, ou leva a um endereço proibido
	ReasonNoAnswer Reason = "no_answer"
	ReasonTLS      Reason = "tls"
	ReasonDenied   Reason = "denied"   // 401 ou 403
	ReasonRejected Reason = "rejected" // outra resposta de erro, ou um redirecionamento
	ReasonProtocol Reason = "protocol" // respondeu, mas não como um servidor MCP
	ReasonTooBig   Reason = "too_big"
)

// text é o motivo como o agente e os registros o leem.
var text = map[Reason]string{
	ReasonNetwork:  "o destino não está liberado na rede desta sandbox; peça a quem administra a plataforma",
	ReasonAddress:  "o endereço do servidor não existe, ou não pode ser alcançado",
	ReasonNoAnswer: "o servidor não respondeu a tempo",
	ReasonTLS:      "o certificado do servidor não é aceito",
	ReasonDenied:   "o servidor recusou a credencial do cadastro; avise quem cuida dele",
	ReasonRejected: "o servidor recusou o pedido",
	ReasonProtocol: "a resposta não é a de um servidor MCP",
	ReasonTooBig:   "a resposta passa do tamanho que a organização aceita",

	ReasonLoginDown:     "o servidor de login não respondeu, ou o endereço dele não pode ser alcançado",
	ReasonNoLogin:       "o servidor não diz onde se faz o login",
	ReasonLoginResource: "o login que o servidor indica é de outro endereço",
	ReasonLoginMetadata: "o servidor de login não segue o que a especificação exige",
	ReasonLoginPKCE:     "o servidor de login não aceita PKCE com S256",
	ReasonLoginClient:   "o servidor de login não cadastrou a plataforma sozinho; quem cuida do servidor precisa informar o client",
	ReasonLoginChanged:  "o servidor passou a indicar um endereço de login que ninguém aprovou; quem cuida dele precisa conferir",
	ReasonScope:         "falta uma permissão no login da pessoa; peça a ela que autorize de novo em " + whereToConnect,
}

// Failure é um pedido que o servidor não atendeu.
type Failure struct {
	Reason Reason
	// cause é o erro da conexão, só para o registro da plataforma.
	cause error
	// refused diz que o servidor não aceitou o token (401), e scopes, o que faltou nele (403).
	refused bool
	scopes  []string
}

func (f *Failure) Error() string { return text[f.Reason] }

// Limites da lista de ferramentas de um servidor.
const (
	maxToolPages = 20
	maxTools     = 500
)

// legacyProtocol abre a sessão com initialize, que todo servidor entende.
const legacyProtocol = "2025-06-18"

// Client fala com os servidores do cadastro. Cada pedido abre e fecha uma sessão: o que o
// servidor manda por SSE e a sessão dele ficam aqui.
type Client struct {
	guard     outbound.Guard
	transport *http.Transport
	auth      *mcpauth.Client
}

// NewClient lê a configuração da instalação: as faixas internas liberadas e o proxy de
// saída, os dois opcionais (ver outbound.Transport).
func NewClient(allowedCIDRs, proxy string) (*Client, error) {
	guard, transport, err := outbound.Transport("CP_MCP_ALLOWED_CIDRS", allowedCIDRs, "CP_MCP_PROXY", proxy)
	if err != nil {
		return nil, err
	}
	transport.DisableKeepAlives = false // os pedidos de uma sessão usam a mesma conexão
	transport.IdleConnTimeout = 30 * time.Second
	return NewClientOver(guard, transport), nil
}

// NewClientOver cria o cliente sobre um transporte que confere o IP de cada conexão.
func NewClientOver(guard outbound.Guard, transport *http.Transport) *Client {
	return &Client{guard: guard, transport: transport, auth: mcpauth.New(guard, transport)}
}

// WrapDial troca como os pedidos conectam (ver outbound.WrapDial). Chame antes de usar.
func (c *Client) WrapDial(wrap func(standby.Dial) standby.Dial) { outbound.WrapDial(c.transport, wrap) }

// limits são o tamanho e a demora de um pedido.
type limits struct {
	bytes int64
	time  time.Duration
}

func limitsOf(p cp.ProfilePolicy) limits {
	return limits{int64(p.MaxMCPKB) << 10, time.Duration(p.MCPSeconds) * time.Second}
}

// trip são os pedidos de uma sessão: acrescenta os cabeçalhos, conta o que chega e guarda
// por que falhou, que o SDK só diria num texto.
type trip struct {
	next    http.RoundTripper
	origin  string
	headers map[string]string

	mu    sync.Mutex
	left  int64
	why   Reason
	cause error // o erro da conexão, para o registro da plataforma
	// Ver Failure.
	refused bool
	scopes  []string
}

func (t *trip) fail(why Reason) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.why == "" {
		t.why = why
	}
}

func (t *trip) reason() Reason {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.why
}

func (t *trip) RoundTrip(r *http.Request) (*http.Response, error) {
	if (cp.MCPServer{URL: r.URL.String()}).Origin() != t.origin {
		t.fail(ReasonAddress)
		return nil, outbound.ErrAddress
	}
	r = r.Clone(r.Context())
	r.Header.Set("User-Agent", "remote-agents-mcp/1")
	for name, value := range t.headers {
		r.Header.Set(name, value)
	}
	resp, err := t.next.RoundTrip(r)
	if err != nil {
		t.mu.Lock()
		t.cause = err
		t.mu.Unlock()
		switch outbound.Why(err) {
		case outbound.BadAddress:
			t.fail(ReasonAddress)
		case outbound.BadTLS:
			t.fail(ReasonTLS)
		default:
			t.fail(ReasonNoAnswer)
		}
		return nil, err
	}
	switch code := resp.StatusCode; {
	case r.Method == http.MethodDelete: // encerrar a sessão é opcional
	case code == http.StatusUnauthorized || code == http.StatusForbidden:
		t.denied(resp)
		t.fail(ReasonDenied)
	case code < 200 || code > 299:
		t.fail(ReasonRejected)
	}
	resp.Body = &counted{resp.Body, t}
	return resp, nil
}

// denied guarda o que o servidor disse do token que recusou.
func (t *trip) denied(resp *http.Response) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if resp.StatusCode == http.StatusUnauthorized {
		t.refused = true
	} else if said := mcpauth.Bearer(resp.Header); said["error"] == "insufficient_scope" {
		t.scopes = cp.CleanMCPScopes(strings.Fields(said["scope"]))
	}
}

var errTooBig = errors.New("resposta grande demais")

// counted para de ler quando a sessão passa do limite.
type counted struct {
	io.ReadCloser
	trip *trip
}

func (c *counted) Read(p []byte) (int, error) {
	n, err := c.ReadCloser.Read(p)
	c.trip.mu.Lock()
	c.trip.left -= int64(n)
	over := c.trip.left < 0
	c.trip.mu.Unlock()
	if over {
		c.trip.fail(ReasonTooBig)
		return 0, errTooBig
	}
	return n, err
}

// do abre uma sessão no servidor, chama use e a fecha.
func (c *Client) do(ctx context.Context, srv cp.MCPServer, headers map[string]string, l limits, use func(ctx context.Context, s *mcp.ClientSession) error) error {
	if !c.guard.AllowsHost(srv.Host()) {
		return &Failure{Reason: ReasonAddress}
	}
	ctx, cancel := context.WithTimeout(ctx, l.time)
	defer cancel()
	t := &trip{next: c.transport, origin: srv.Origin(), headers: headers, left: l.bytes}
	client := mcp.NewClient(&mcp.Implementation{Name: "remote-agents", Version: "1"}, &mcp.ClientOptions{Capabilities: &mcp.ClientCapabilities{}})
	session, err := client.Connect(ctx, &mcp.StreamableClientTransport{
		Endpoint:             srv.URL,
		HTTPClient:           &http.Client{Transport: t, Timeout: l.time, CheckRedirect: outbound.NoRedirect},
		MaxRetries:           -1,
		DisableStandaloneSSE: true,
		MaxEventSize:         int(l.bytes),
	}, &mcp.ClientSessionOptions{ProtocolVersion: legacyProtocol})
	if err == nil {
		err = use(ctx, session)
		_ = session.Close()
	}
	return explain(ctx, err, t, newMask(headers))
}

// explain troca o erro pelo motivo. O que o próprio servidor respondeu como erro do
// protocolo passa: é a resposta dele ao agente.
func explain(ctx context.Context, err error, t *trip, m mask) error {
	why := t.reason()
	var answered *jsonrpc.Error
	switch {
	case err == nil:
		return nil
	case why != "":
		return &Failure{Reason: why, cause: t.cause, refused: t.refused, scopes: t.scopes}
	case ctx.Err() != nil:
		return &Failure{Reason: ReasonNoAnswer}
	case errors.As(err, &answered):
		return m.failure(answered)
	}
	return &Failure{Reason: ReasonProtocol}
}

// tools traz as ferramentas do servidor, sem a credencial, se ele a repetir.
func (c *Client) tools(ctx context.Context, srv cp.MCPServer, headers map[string]string, l limits) ([]*mcp.Tool, error) {
	var out []*mcp.Tool
	m := newMask(headers)
	err := c.do(ctx, srv, headers, l, func(ctx context.Context, s *mcp.ClientSession) error {
		params := &mcp.ListToolsParams{}
		for range maxToolPages {
			page, err := s.ListTools(ctx, params)
			if err != nil {
				return err
			}
			if page, err = clean(m, page); err != nil {
				return err
			}
			out = append(out, page.Tools...)
			if page.NextCursor == "" || len(out) >= maxTools {
				break
			}
			params = &mcp.ListToolsParams{Cursor: page.NextCursor}
		}
		out = out[:min(len(out), maxTools)]
		return nil
	})
	return out, err
}

// call usa uma ferramenta do servidor e devolve a resposta sem a credencial.
func (c *Client) call(ctx context.Context, srv cp.MCPServer, headers map[string]string, l limits, params *mcp.CallToolParams) (*mcp.CallToolResult, error) {
	var out *mcp.CallToolResult
	err := c.do(ctx, srv, headers, l, func(ctx context.Context, s *mcp.ClientSession) (err error) {
		if out, err = s.CallTool(ctx, params); err != nil {
			return err
		}
		out, err = clean(newMask(headers), out)
		return err
	})
	return out, err
}

package protocol

import (
	"encoding/json"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	// TypeBrowser pede ao agentd uma ação no navegador da sandbox. O pedido
	// (BrowserRequest) e a resposta (BrowserReply) vão em Data.
	TypeBrowser = "browser"
	// FeatureBrowser: a sandbox tem o navegador e atende TypeBrowser.
	FeatureBrowser = "browser"
	// BrowserDir é onde o navegador é montado na sandbox, só para leitura.
	BrowserDir = "/opt/browser"
	// BrowserTimeout é quanto uma ação pode levar na sandbox.
	BrowserTimeout = 20 * time.Second
)

// As ações do navegador (BrowserRequest.Action).
const (
	BrowserOpen       = "open"
	BrowserRead       = "read"
	BrowserClick      = "click"
	BrowserType       = "type"
	BrowserWait       = "wait"
	BrowserScreenshot = "screenshot"
	BrowserLogs       = "logs"
)

// Limites do navegador.
const (
	MaxPrintSize      = 512 << 10
	MaxBrowserText    = 20_000 // letras do texto da página
	MaxBrowserInput   = 8 << 10
	maxBrowserRequest = 6*MaxBrowserInput + 16<<10 // "<" vira \u003c
	maxBrowserURL     = 2048
	maxBrowserTarget  = 512
	MinViewport       = 240
	MaxViewport       = 2560
	// MaxBrowserWait é a maior espera pedida; cabe em BrowserTimeout.
	MaxBrowserWait = 15
)

// Códigos de recusa do navegador (ControlMessage.ErrorCode). A mensagem de todos é
// escrita pelo agentd para o agente ler.
const (
	// ErrCodeBrowser é uma ação que não deu certo: o elemento não existe, a página
	// não abriu.
	ErrCodeBrowser = "browser_failed"
	// ErrCodeBrowserMemory é falta de memória na sandbox.
	ErrCodeBrowserMemory = "browser_memory"
)

// BrowserRequest é uma ação no navegador. Cada sessão do agente tem a página dela.
type BrowserRequest struct {
	Action string `json:"action"`
	URL    string `json:"url,omitempty"`
	// Width e Height são o tamanho da janela; zero mantém o de antes.
	Width  int `json:"width,omitempty"`
	Height int `json:"height,omitempty"`
	// Target é a referência de um elemento da última leitura (ex.: e12) ou um seletor CSS.
	Target string `json:"target,omitempty"`
	Text   string `json:"text,omitempty"`
	// Enter aperta Enter depois de digitar.
	Enter bool `json:"enter,omitempty"`
	// Seconds é quanto esperar.
	Seconds int `json:"seconds,omitempty"`
	// Full pede o print da página inteira, e não só do que está à vista.
	Full bool `json:"full,omitempty"`
}

// Validate confere o pedido, dos dois lados do canal.
func (r BrowserRequest) Validate() error {
	invalid := func(what string) error { return fmt.Errorf("%w: %s", ErrInvalidMessage, what) }
	viewport := func(n int) bool { return n == 0 || n >= MinViewport && n <= MaxViewport }
	switch {
	case !slices.Contains([]string{BrowserOpen, BrowserRead, BrowserClick, BrowserType, BrowserWait, BrowserScreenshot, BrowserLogs}, r.Action):
		return invalid("ação do navegador")
	case !viewport(r.Width) || !viewport(r.Height):
		return invalid(fmt.Sprintf("a janela vai de %d a %d pontos", MinViewport, MaxViewport))
	case len(r.Target) > maxBrowserTarget:
		return invalid("elemento grande demais")
	case len(r.Text) > MaxBrowserInput || !utf8.ValidString(r.Text):
		return invalid(fmt.Sprintf("o texto passa de %d bytes", MaxBrowserInput))
	case r.Seconds < 0 || r.Seconds > MaxBrowserWait:
		return invalid(fmt.Sprintf("a espera vai até %d segundos", MaxBrowserWait))
	case (r.Action == BrowserClick || r.Action == BrowserType) && strings.TrimSpace(r.Target) == "":
		return invalid("diga o elemento")
	case r.Action == BrowserOpen && !validPageURL(r.URL):
		return invalid("o endereço precisa ser http ou https, sem usuário e senha")
	}
	return nil
}

// validPageURL recusa file:, chrome: e os outros esquemas: só páginas da web.
func validPageURL(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && len(raw) <= maxBrowserURL && (u.Scheme == "http" || u.Scheme == "https") && u.Hostname() != "" && u.User == nil
}

// BrowserReply é o que a ação devolveu. Título, texto, elementos e registros vêm da
// página: não são confiáveis.
type BrowserReply struct {
	URL   string `json:"url,omitempty"`
	Title string `json:"title,omitempty"`
	// Status é o código HTTP da página aberta.
	Status    int              `json:"status,omitempty"`
	Text      string           `json:"text,omitempty"`
	Truncated bool             `json:"truncated,omitempty"`
	Elements  []BrowserElement `json:"elements,omitempty"`
	Logs      []BrowserLog     `json:"logs,omitempty"`
	// Errors conta os erros de console e de rede ainda não lidos.
	Errors int `json:"errors,omitempty"`
	// Notices são avisos do agentd, e não da página.
	Notices []string `json:"notices,omitempty"`
	// Image é o print, em PNG ou JPEG (ImageType).
	Image     []byte `json:"image,omitempty"`
	ImageType string `json:"imageType,omitempty"`
}

// BrowserElement é algo em que se clica ou digita.
type BrowserElement struct {
	Ref   string `json:"ref"`
	Role  string `json:"role"`
	Name  string `json:"name,omitempty"`
	Value string `json:"value,omitempty"`
	State string `json:"state,omitempty"`
}

// BrowserLog é uma linha do console ou um pedido de rede que falhou.
type BrowserLog struct {
	Kind string `json:"kind"`
	Text string `json:"text"`
}

// NewBrowser pede a ação na página da sessão.
func NewBrowser(requestID, session string, req BrowserRequest) (ControlMessage, error) {
	data, err := json.Marshal(req)
	return ControlMessage{Type: TypeBrowser, RequestID: requestID, Session: session, Data: data}, err
}

// Browser lê e confere o pedido de uma mensagem TypeBrowser.
func (m ControlMessage) Browser() (BrowserRequest, error) {
	var req BrowserRequest
	if len(m.Data) > maxBrowserRequest {
		return req, fmt.Errorf("%w: pedido grande demais", ErrInvalidMessage)
	}
	if err := json.Unmarshal(m.Data, &req); err != nil {
		return req, fmt.Errorf("%w: pedido do navegador", ErrInvalidMessage)
	}
	return req, req.Validate()
}

package browser

import (
	"cmp"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"remote-agents/internal/protocol"
)

//go:embed page.js
var pageScript string

const (
	// loadWait é quanto se espera a página carregar antes de responder com o que há.
	loadWait = 12 * time.Second
	// settle é o tempo que a página tem para reagir a um clique ou a uma tecla.
	settle     = 300 * time.Millisecond
	poll       = 50 * time.Millisecond
	maxLogs    = 100
	maxLogText = 500
	maxNotices = 5
	maxPending = 1000
	// maxFullHeight limita o print da página inteira.
	maxFullHeight = 4000
)

const proxyRefusal = "o proxy de saída recusou este destino: ele não está liberado para a sandbox, ou é da rede interna. Diga à pessoa qual destino falta e para quê"

// page é uma página de uma sessão do agente, num contexto só dela.
type page struct {
	proc    *process
	key     pageKey
	context string

	acting gate // uma ação por vez

	mu      sync.Mutex
	target  string
	cdp     string // a sessão do protocolo
	frame   string
	loading bool
	status  int
	// refused diz que quem respondeu foi o proxy de saída, e não o destino.
	refused bool
	// dead é a página que caiu ou parou de responder: só abrir outra resolve.
	dead     bool
	used     time.Time
	logs     []protocol.BrowserLog
	errors   int
	notices  []string
	requests map[string]string
}

func (b *Browser) newPage(ctx context.Context, proc *process, key pageKey) (*page, error) {
	p := &page{proc: proc, key: key, acting: newGate(), used: time.Now(), requests: map[string]string{}}
	var created struct {
		BrowserContextID string `json:"browserContextId"`
	}
	params := map[string]any{"disposeOnDetach": true}
	if key.remote { // até o localhost vai ao proxy, que o recusa
		params["proxyServer"], params["proxyBypassList"] = proxyServer(b.Proxy), "<-loopback>"
	}
	if err := proc.call(ctx, "", "Target.createBrowserContext", params, &created); err != nil {
		return nil, err
	}
	p.context = created.BrowserContextID
	b.mu.Lock()
	if b.proc != proc {
		b.mu.Unlock()
		return nil, errClosed
	}
	b.pages[key] = p
	b.mu.Unlock()
	if err := p.prepare(ctx); err != nil {
		b.discard(b.leaving(key))
		return nil, err
	}
	return p, nil
}

func (p *page) prepare(ctx context.Context) error {
	if err := p.proc.call(ctx, "", "Browser.setDownloadBehavior", map[string]any{"behavior": "deny", "browserContextId": p.context}, nil); err != nil {
		return err
	}
	var target struct {
		TargetID string `json:"targetId"`
	}
	if err := p.proc.call(ctx, "", "Target.createTarget", map[string]any{"url": "about:blank", "browserContextId": p.context}, &target); err != nil {
		return err
	}
	var attached struct {
		SessionID string `json:"sessionId"`
	}
	if err := p.proc.call(ctx, "", "Target.attachToTarget", map[string]any{"targetId": target.TargetID, "flatten": true}, &attached); err != nil {
		return err
	}
	p.mu.Lock()
	p.target, p.cdp = target.TargetID, attached.SessionID
	p.mu.Unlock()
	for _, domain := range []string{"Page", "Runtime", "Network", "Log", "Inspector"} {
		if err := p.call(ctx, domain+".enable", map[string]any{}, nil); err != nil {
			return err
		}
	}
	var tree struct {
		FrameTree struct {
			Frame struct {
				ID string `json:"id"`
			} `json:"frame"`
		} `json:"frameTree"`
	}
	if err := p.call(ctx, "Page.getFrameTree", map[string]any{}, &tree); err != nil {
		return err
	}
	p.mu.Lock()
	p.frame = tree.FrameTree.Frame.ID
	p.mu.Unlock()
	return p.resize(ctx, defaultWidth, defaultHeight)
}

// call manda um comando à página. A que não responde no prazo está presa (um script sem
// fim, por exemplo) e não serve mais: o próximo browser_open a troca por outra.
func (p *page) call(ctx context.Context, method string, params, out any) error {
	err := p.proc.call(ctx, p.cdp, method, params, out)
	if errors.Is(err, context.DeadlineExceeded) {
		p.mu.Lock()
		p.dead = true
		p.mu.Unlock()
	}
	return err
}

func (p *page) touch() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.used = time.Now()
}

func (p *page) lastUse() time.Time {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.used
}

func (p *page) crashed() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.dead
}

func (p *page) is(cdp string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.cdp == cdp
}

// isOther diz se target é uma janela que a página abriu. Antes de ela existir, é ela.
func (p *page) isOther(target string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.target != "" && p.target != target
}

func (p *page) do(ctx context.Context, req protocol.BrowserRequest) (protocol.BrowserReply, error) {
	var reply protocol.BrowserReply
	var err error
	switch req.Action {
	case protocol.BrowserOpen:
		reply.Status, err = p.open(ctx, req)
	case protocol.BrowserRead:
		reply, err = p.read(ctx, req.Target)
	case protocol.BrowserClick:
		err = p.click(ctx, req.Target)
	case protocol.BrowserType:
		err = p.typeText(ctx, req)
	case protocol.BrowserWait:
		err = p.wait(ctx, req)
	case protocol.BrowserScreenshot:
		reply.Image, reply.ImageType, err = p.screenshot(ctx, req.Full)
	case protocol.BrowserLogs:
		reply.Logs = p.takeLogs()
	}
	if err != nil {
		return reply, err
	}
	return reply, p.describe(ctx, &reply)
}

// describe diz onde a página está agora e o que aconteceu desde a última ação.
func (p *page) describe(ctx context.Context, reply *protocol.BrowserReply) error {
	var history struct {
		CurrentIndex int `json:"currentIndex"`
		Entries      []struct {
			URL   string `json:"url"`
			Title string `json:"title"`
		} `json:"entries"`
	}
	if err := p.call(ctx, "Page.getNavigationHistory", map[string]any{}, &history); err != nil {
		return err
	}
	if i := history.CurrentIndex; i >= 0 && i < len(history.Entries) {
		reply.URL, reply.Title = clip(history.Entries[i].URL, maxLogText), clip(history.Entries[i].Title, 200)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	reply.Errors, reply.Notices = p.errors, append(reply.Notices, p.notices...)
	if p.loading {
		reply.Notices = append(reply.Notices, "a página ainda está carregando")
	}
	p.notices = nil
	return nil
}

func (p *page) resize(ctx context.Context, width, height int) error {
	return p.call(ctx, "Emulation.setDeviceMetricsOverride", map[string]any{
		"width": width, "height": height, "deviceScaleFactor": 1, "mobile": width < 600,
	}, nil)
}

// open vai ao endereço e espera carregar. Uma página lenta não é erro: a resposta diz
// que ela ainda carrega.
func (p *page) open(ctx context.Context, req protocol.BrowserRequest) (int, error) {
	if req.Width != 0 || req.Height != 0 {
		if err := p.resize(ctx, cmp.Or(req.Width, defaultWidth), cmp.Or(req.Height, defaultHeight)); err != nil {
			return 0, err
		}
	}
	p.mu.Lock()
	p.status, p.refused, p.logs, p.errors, p.notices = 0, false, nil, 0, nil
	p.mu.Unlock()
	var result struct {
		ErrorText  string `json:"errorText"`
		IsDownload bool   `json:"isDownload"`
	}
	if err := p.call(ctx, "Page.navigate", map[string]any{"url": req.URL}, &result); err != nil {
		return 0, err
	}
	switch {
	case result.IsDownload:
		return 0, failed("o endereço é um arquivo para baixar, e o navegador não baixa arquivos: use curl")
	case result.ErrorText == "net::ERR_TUNNEL_CONNECTION_FAILED":
		return 0, failed(proxyRefusal)
	case result.ErrorText == "net::ERR_CONNECTION_REFUSED":
		return 0, failed("nada atende neste endereço: confira se o servidor está no ar e em que porta")
	case result.ErrorText != "":
		return 0, failed("a página não abriu: %s", result.ErrorText)
	}
	if err := p.loaded(ctx); err != nil {
		return 0, err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.refused {
		p.notices = nil
		return 0, failed(proxyRefusal)
	}
	return p.status, nil
}

// loaded espera a página reagir e terminar de carregar, até loadWait.
func (p *page) loaded(ctx context.Context) error {
	if err := pause(ctx, settle); err != nil {
		return err
	}
	return p.until(ctx, loadWait, func() (bool, error) {
		p.mu.Lock()
		defer p.mu.Unlock()
		return !p.loading || p.dead, nil
	})
}

// until confere cond de tempos em tempos, até ela valer ou limit passar.
func (p *page) until(ctx context.Context, limit time.Duration, cond func() (bool, error)) error {
	for end := time.Now().Add(limit); ; {
		if ok, err := cond(); ok || err != nil || time.Now().After(end) {
			return err
		}
		if err := pause(ctx, poll); err != nil {
			return err
		}
	}
}

func pause(ctx context.Context, d time.Duration) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(d):
		return nil
	}
}

// scriptResult é o que page.js devolve, conforme a ação.
type scriptResult struct {
	Error     string                    `json:"error"`
	OK        bool                      `json:"ok"`
	Done      bool                      `json:"done"`
	X         float64                   `json:"x"`
	Y         float64                   `json:"y"`
	Text      string                    `json:"text"`
	Truncated bool                      `json:"truncated"`
	Elements  []protocol.BrowserElement `json:"elements"`
}

// script roda page.js no mundo isolado do documento de agora.
func (p *page) script(ctx context.Context, action, target, text string) (scriptResult, error) {
	var world struct {
		ID int `json:"executionContextId"`
	}
	if err := p.call(ctx, "Page.createIsolatedWorld", map[string]any{"frameId": p.frame, "worldName": "agentd"}, &world); err != nil {
		return scriptResult{}, err
	}
	var out struct {
		Result struct {
			Value scriptResult `json:"value"`
		} `json:"result"`
		Exception *struct {
			Text string `json:"text"`
		} `json:"exceptionDetails"`
	}
	args := []map[string]any{{"value": action}, {"value": target}, {"value": text}}
	if err := p.call(ctx, "Runtime.callFunctionOn", map[string]any{
		"functionDeclaration": pageScript, "executionContextId": world.ID, "arguments": args, "returnByValue": true,
	}, &out); err != nil {
		return scriptResult{}, err
	}
	switch {
	case out.Exception != nil:
		return scriptResult{}, failed("a página não deixou concluir a ação; leia-a de novo")
	case out.Result.Value.Error != "":
		return scriptResult{}, failed("%s", clip(out.Result.Value.Error, 2*maxLogText))
	}
	return out.Result.Value, nil
}

func (p *page) read(ctx context.Context, target string) (protocol.BrowserReply, error) {
	res, err := p.script(ctx, "read", target, strconv.Itoa(protocol.MaxBrowserText))
	return protocol.BrowserReply{Text: res.Text, Truncated: res.Truncated, Elements: res.Elements}, err
}

func (p *page) click(ctx context.Context, target string) error {
	at, err := p.script(ctx, "click", target, "")
	if err != nil {
		return err
	}
	for _, kind := range []string{"mouseMoved", "mousePressed", "mouseReleased"} {
		event := map[string]any{"type": kind, "x": at.X, "y": at.Y}
		if kind != "mouseMoved" {
			event["button"], event["clickCount"] = "left", 1
		}
		if err := p.call(ctx, "Input.dispatchMouseEvent", event, nil); err != nil {
			return err
		}
	}
	return p.loaded(ctx)
}

func (p *page) typeText(ctx context.Context, req protocol.BrowserRequest) error {
	res, err := p.script(ctx, "type", req.Target, req.Text)
	if err != nil {
		return err
	}
	if !res.Done {
		if err := p.call(ctx, "Input.insertText", map[string]any{"text": req.Text}, nil); err != nil {
			return err
		}
	}
	if req.Enter {
		key := map[string]any{"key": "Enter", "code": "Enter", "windowsVirtualKeyCode": 13, "text": "\r"}
		for _, kind := range []string{"keyDown", "keyUp"} {
			key["type"] = kind
			if err := p.call(ctx, "Input.dispatchKeyEvent", key, nil); err != nil {
				return err
			}
			delete(key, "text")
		}
	}
	return p.loaded(ctx)
}

// wait espera um elemento ou um texto aparecer ou, sem nenhum dos dois, o tempo pedido.
func (p *page) wait(ctx context.Context, req protocol.BrowserRequest) error {
	limit := time.Duration(cmp.Or(req.Seconds, 10)) * time.Second
	if req.Target == "" && req.Text == "" {
		return pause(ctx, limit)
	}
	found := false
	err := p.until(ctx, limit, func() (bool, error) {
		for _, c := range []struct{ action, value string }{{"has", req.Target}, {"hasText", req.Text}} {
			if c.value == "" {
				continue
			}
			// Trocar de página no meio derruba o script: tenta de novo.
			res, err := p.script(ctx, c.action, req.Target, req.Text)
			if err != nil || !res.OK {
				return false, ctx.Err()
			}
		}
		found = true
		return true, nil
	})
	if err == nil && !found {
		return failed("não apareceu em %d segundos", int(limit.Seconds()))
	}
	return err
}

// screenshot tira o print em PNG e, se passar do limite, em JPEG, cada vez menor.
func (p *page) screenshot(ctx context.Context, full bool) ([]byte, string, error) {
	var metrics struct {
		Content struct {
			Width  float64 `json:"width"`
			Height float64 `json:"height"`
		} `json:"cssContentSize"`
		View struct {
			Width  float64 `json:"clientWidth"`
			Height float64 `json:"clientHeight"`
			X      float64 `json:"pageX"`
			Y      float64 `json:"pageY"`
		} `json:"cssLayoutViewport"`
	}
	if err := p.call(ctx, "Page.getLayoutMetrics", map[string]any{}, &metrics); err != nil {
		return nil, "", err
	}
	area := map[string]any{"x": metrics.View.X, "y": metrics.View.Y, "width": metrics.View.Width, "height": metrics.View.Height}
	if full {
		area = map[string]any{"x": 0, "y": 0, "width": min(metrics.Content.Width, protocol.MaxViewport), "height": min(metrics.Content.Height, maxFullHeight)}
		if metrics.Content.Height > maxFullHeight {
			p.notice(fmt.Sprintf("o print vai só até %d pontos de altura", maxFullHeight))
		}
	}
	for _, try := range []struct {
		format  string
		quality int
		scale   float64
	}{{"png", 0, 1}, {"jpeg", 80, 1}, {"jpeg", 60, 1}, {"jpeg", 60, 0.5}, {"jpeg", 30, 0.25}} {
		area["scale"] = try.scale
		params := map[string]any{"format": try.format, "clip": area, "captureBeyondViewport": full}
		if try.quality > 0 {
			params["quality"] = try.quality
		}
		var shot struct {
			Data []byte `json:"data"`
		}
		if err := p.call(ctx, "Page.captureScreenshot", params, &shot); err != nil {
			return nil, "", err
		}
		if len(shot.Data) <= protocol.MaxPrintSize {
			return shot.Data, "image/" + try.format, nil
		}
	}
	return nil, "", failed("o print ficou grande demais: diminua a janela em browser_open")
}

func (p *page) takeLogs() []protocol.BrowserLog {
	p.mu.Lock()
	defer p.mu.Unlock()
	logs := p.logs
	p.logs, p.errors = nil, 0
	return logs
}

func (p *page) notice(text string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.addNotice(text)
}

func (p *page) addNotice(text string) {
	if len(p.notices) < maxNotices {
		p.notices = append(p.notices, text)
	}
}

// addLog guarda as linhas mais recentes.
func (p *page) addLog(kind, text string) {
	if kind == "error" || kind == "network" {
		p.errors++
	}
	p.logs = append(p.logs, protocol.BrowserLog{Kind: kind, Text: clip(text, maxLogText)})
	if len(p.logs) > maxLogs {
		p.logs = p.logs[1:]
	}
}

// clip corta o texto em max letras, sem quebrar nenhuma.
func clip(s string, max int) string {
	s = strings.ToValidUTF8(s, "")
	if r := []rune(s); len(r) > max {
		return string(r[:max]) + "…"
	}
	return s
}

// event acompanha a página. Roda na goroutine que lê do navegador: não espera nada.
func (p *page) event(method string, params json.RawMessage) {
	var e eventParams
	if json.Unmarshal(params, &e) != nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	switch method {
	case "Page.frameStartedLoading", "Page.frameStoppedLoading":
		if e.FrameID == p.frame {
			p.loading = method == "Page.frameStartedLoading"
		}
	case "Page.javascriptDialogOpening":
		// Sair da página é o que o agente pediu; o resto é respondido com "não".
		p.proc.post(p.cdp, "Page.handleJavaScriptDialog", map[string]any{"accept": e.Type == "beforeunload"})
		if e.Type != "beforeunload" {
			p.addLog("dialog", e.Type+": "+e.Message)
			p.addNotice("a página abriu uma caixa de diálogo, que foi dispensada; o texto está em browser_logs")
		}
	case "Page.windowOpen":
		p.addLog("popup", e.URL)
		p.addNotice("a página tentou abrir outra janela, que foi fechada; o endereço está em browser_logs")
	case "Inspector.targetCrashed":
		p.dead = true
	case "Runtime.consoleAPICalled":
		p.addLog(consoleKind(e.Type), e.console())
	case "Runtime.exceptionThrown":
		p.addLog("error", cmp.Or(e.ExceptionDetails.Exception.Description, e.ExceptionDetails.Text))
	case "Log.entryAdded":
		if e.Entry.Source != "network" { // esses vêm dos eventos de rede, com mais detalhe
			p.addLog(consoleKind(e.Entry.Level), e.Entry.Text)
		}
	case "Network.requestWillBeSent":
		if len(p.requests) < maxPending {
			p.requests[e.RequestID] = e.Request.Method + " " + e.Request.URL
		}
	case "Network.responseReceived":
		if e.Type == "Document" && e.FrameID == p.frame {
			p.status = e.Response.Status
			if p.refused = e.fromProxy(); p.refused {
				p.addNotice(proxyRefusal)
			}
		}
		if e.Response.Status >= 400 {
			p.addLog("network", fmt.Sprintf("%d %s", e.Response.Status, cmp.Or(p.requests[e.RequestID], e.Response.URL)))
		}
	case "Network.loadingFinished":
		delete(p.requests, e.RequestID)
	case "Network.loadingFailed":
		if !e.Canceled {
			p.addLog("network", e.ErrorText+" "+p.requests[e.RequestID])
		}
		delete(p.requests, e.RequestID)
	}
}

// eventParams junta os campos dos eventos acompanhados.
type eventParams struct {
	FrameID   string `json:"frameId"`
	RequestID string `json:"requestId"`
	Type      string `json:"type"`
	Message   string `json:"message"`
	URL       string `json:"url"`
	ErrorText string `json:"errorText"`
	Canceled  bool   `json:"canceled"`
	Request   struct {
		Method string `json:"method"`
		URL    string `json:"url"`
	} `json:"request"`
	Response struct {
		URL     string            `json:"url"`
		Status  int               `json:"status"`
		Headers map[string]string `json:"headers"`
	} `json:"response"`
	Entry struct {
		Source string `json:"source"`
		Level  string `json:"level"`
		Text   string `json:"text"`
	} `json:"entry"`
	Args             []remoteObject `json:"args"`
	ExceptionDetails struct {
		Text      string       `json:"text"`
		Exception remoteObject `json:"exception"`
	} `json:"exceptionDetails"`
}

// fromProxy diz se a resposta é uma recusa do proxy de saída, que a marca.
func (e eventParams) fromProxy() bool {
	for name, value := range e.Response.Headers {
		if strings.EqualFold(name, protocol.HeaderProxyStatus) && value == protocol.ProxyDenied {
			return true
		}
	}
	return false
}

type remoteObject struct {
	Type        string          `json:"type"`
	Value       json.RawMessage `json:"value"`
	Description string          `json:"description"`
	Preview     *struct {
		Properties []struct {
			Name  string `json:"name"`
			Value string `json:"value"`
		} `json:"properties"`
	} `json:"preview"`
}

// console escreve os argumentos de um console.log como o navegador os mostra.
func (e eventParams) console() string {
	parts := make([]string, 0, len(e.Args))
	for _, a := range e.Args {
		var text string
		switch {
		case string(a.Value) != "null" && json.Unmarshal(a.Value, &text) == nil:
		case len(a.Value) > 0:
			text = string(a.Value)
		case a.Preview != nil && a.Description == "Object":
			fields := make([]string, 0, len(a.Preview.Properties))
			for _, f := range a.Preview.Properties {
				fields = append(fields, f.Name+": "+f.Value)
			}
			text = "{" + strings.Join(fields, ", ") + "}"
		default:
			text = cmp.Or(a.Description, a.Type)
		}
		parts = append(parts, text)
	}
	return strings.Join(parts, " ")
}

func consoleKind(kind string) string {
	switch kind {
	case "error", "assert":
		return "error"
	case "warning":
		return "warning"
	}
	return "log"
}

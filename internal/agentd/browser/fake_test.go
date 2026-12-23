package browser

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"remote-agents/internal/protocol"
)

// Nos testes, o navegador é este mesmo binário: o script de fakeInstall o roda com
// FAKE_BROWSER, e ele responde pelos descritores 3 e 4 como o Chromium.
func TestMain(m *testing.M) {
	if os.Getenv("FAKE_BROWSER") != "" {
		fakeBrowser()
		return
	}
	os.Exit(m.Run())
}

// fakeInstall monta uma pasta como a da imagem e devolve onde ficam as opções com que o
// navegador abriu.
func fakeInstall(t *testing.T) (dir, opened string) {
	t.Helper()
	dir = t.TempDir()
	opened = filepath.Join(dir, "aberto")
	path := filepath.Join(dir, binary)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	script := fmt.Sprintf("#!/bin/sh\n(env; echo; for a in \"$@\"; do echo \"$a\"; done) > '%s'\nFAKE_BROWSER=1 exec '%s'\n", opened, os.Args[0])
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return dir, opened
}

type fakeChromium struct {
	out  *os.File
	next int
	url  map[string]string // por sessão do protocolo
}

func (f *fakeChromium) write(m map[string]any) {
	data, _ := json.Marshal(m)
	_, _ = f.out.Write(append(data, 0))
}

func (f *fakeChromium) event(session, method string, params map[string]any) {
	f.write(map[string]any{"sessionId": session, "method": method, "params": params})
}

// params são os campos dos comandos que o imitador usa.
type fakeParams struct {
	URL       string `json:"url"`
	TargetID  string `json:"targetId"`
	Context   string `json:"browserContextId"`
	Proxy     string `json:"proxyServer"`
	Bypass    string `json:"proxyBypassList"`
	Format    string `json:"format"`
	Text      string `json:"text"`
	Accept    bool   `json:"accept"`
	Arguments []struct {
		Value string `json:"value"`
	} `json:"arguments"`
	Clip struct {
		Scale  float64 `json:"scale"`
		Height float64 `json:"height"`
	} `json:"clip"`
}

func fakeBrowser() {
	f := &fakeChromium{out: os.NewFile(4, "saida"), url: map[string]string{}}
	in := bufio.NewReader(os.NewFile(3, "entrada"))
	_, _ = f.out.WriteString("isto não é JSON\x00")
	for {
		data, err := in.ReadBytes(0)
		if err != nil {
			return
		}
		var m message
		var p fakeParams
		_ = json.Unmarshal(bytes.TrimSuffix(data, []byte{0}), &m)
		_ = json.Unmarshal(m.Params, &p)
		result, refusal := f.answer(m.Session, m.Method, p)
		switch {
		case refusal == "calado":
		case refusal != "":
			f.write(map[string]any{"id": m.ID, "error": map[string]any{"message": refusal}})
		default:
			f.write(map[string]any{"id": m.ID, "result": result})
		}
	}
}

func (f *fakeChromium) answer(session, method string, p fakeParams) (result map[string]any, refusal string) {
	switch method {
	case "Target.createBrowserContext":
		f.next++
		id := fmt.Sprintf("ctx-%d", f.next)
		if p.Proxy != "" {
			id += " " + p.Proxy + " " + p.Bypass
		}
		return map[string]any{"browserContextId": id}, ""
	case "Target.createTarget":
		id := "alvo-" + p.Context
		f.event("", "Target.targetCreated", map[string]any{"targetInfo": map[string]any{"targetId": id, "type": "page", "browserContextId": p.Context}})
		return map[string]any{"targetId": id}, ""
	case "Target.attachToTarget":
		f.url[p.TargetID] = "about:blank"
		return map[string]any{"sessionId": p.TargetID}, ""
	case "Target.closeTarget":
		f.event(strings.TrimPrefix(p.TargetID, "janela-"), "Runtime.consoleAPICalled", map[string]any{"type": "log", "args": []any{map[string]any{"type": "string", "value": "janela fechada"}}})
	case "Page.getFrameTree":
		return map[string]any{"frameTree": map[string]any{"frame": map[string]any{"id": "quadro"}}}, ""
	case "Page.getNavigationHistory":
		return map[string]any{"currentIndex": 0, "entries": []any{map[string]any{"url": f.url[session], "title": "Loja " + session}}}, ""
	case "Page.navigate":
		return f.navigate(session, p.URL)
	case "Page.createIsolatedWorld":
		if strings.HasSuffix(f.url[session], "/sem-mundo") {
			return nil, "Cannot find context"
		}
		return map[string]any{"executionContextId": 7}, ""
	case "Runtime.callFunctionOn":
		return f.script(session, p)
	case "Page.handleJavaScriptDialog":
		f.event(session, "Runtime.consoleAPICalled", map[string]any{"type": "log", "args": []any{map[string]any{"type": "boolean", "value": p.Accept}}})
	case "Page.getLayoutMetrics":
		return map[string]any{
			"cssContentSize": map[string]any{"width": 1280, "height": 9000}, "cssLayoutViewport": map[string]any{"clientWidth": 1280, "clientHeight": 800},
		}, ""
	case "Page.captureScreenshot":
		size := 10
		switch path := f.url[session]; {
		case strings.HasSuffix(path, "/pesada") && p.Clip.Scale == 1, strings.HasSuffix(path, "/enorme"):
			size = protocol.MaxPrintSize + 1
		}
		return map[string]any{"data": bytes.Repeat([]byte(p.Format[:1]), size)}, ""
	}
	return map[string]any{}, ""
}

// navigate abre a página que o caminho pede.
func (f *fakeChromium) navigate(session, raw string) (map[string]any, string) {
	u, _ := url.Parse(raw)
	log := func(kind string, args ...any) {
		f.event(session, "Runtime.consoleAPICalled", map[string]any{"type": kind, "args": args})
	}
	f.event(session, "Page.frameStartedLoading", map[string]any{"frameId": "quadro"})
	switch u.Path {
	case "/baixar":
		return map[string]any{"isDownload": true}, ""
	case "/recusada":
		return map[string]any{"errorText": "net::ERR_TUNNEL_CONNECTION_FAILED"}, ""
	case "/fechada":
		return map[string]any{"errorText": "net::ERR_CONNECTION_REFUSED"}, ""
	case "/quebrada":
		return map[string]any{"errorText": "net::ERR_ABORTED"}, ""
	case "/recusa":
		return nil, "Cannot navigate"
	case "/cai":
		os.Exit(1)
	case "/negada":
		f.event(session, "Network.responseReceived", map[string]any{"requestId": "d", "type": "Document", "frameId": "quadro", "response": map[string]any{
			"status": 403, "headers": map[string]any{"proxy-status": protocol.ProxyDenied},
		}})
		f.event(session, "Page.frameStoppedLoading", map[string]any{"frameId": "quadro"})
		return map[string]any{}, ""
	case "/calada":
		return nil, "calado"
	case "/trava":
		f.event(session, "Inspector.targetCrashed", nil)
	case "/dialogo":
		f.event(session, "Page.javascriptDialogOpening", map[string]any{"type": "alert", "message": "cuidado"})
		f.event(session, "Page.javascriptDialogOpening", map[string]any{"type": "beforeunload"})
	case "/janela":
		f.event(session, "Page.windowOpen", map[string]any{"url": "http://localhost/outra"})
		f.event("", "Target.targetCreated", map[string]any{"targetInfo": map[string]any{
			"targetId": "janela-" + session, "type": "page", "browserContextId": strings.TrimPrefix(session, "alvo-"),
		}})
	case "/registros":
		object := map[string]any{"type": "object", "description": "Object", "preview": map[string]any{"properties": []any{map[string]any{"name": "vezes", "value": "1"}}}}
		log("log", map[string]any{"type": "string", "value": "oi"}, map[string]any{"type": "number", "value": 3}, map[string]any{"type": "object", "value": nil}, object, map[string]any{"type": "undefined"})
		log("error", map[string]any{"type": "string", "value": strings.Repeat("é", 2*maxLogText)})
		f.event(session, "Runtime.exceptionThrown", map[string]any{"exceptionDetails": map[string]any{"text": "Uncaught", "exception": map[string]any{"description": "Error: quebrou"}}})
		f.event(session, "Log.entryAdded", map[string]any{"entry": map[string]any{"source": "security", "level": "warning", "text": "conteúdo misto"}})
		f.event(session, "Log.entryAdded", map[string]any{"entry": map[string]any{"source": "network", "level": "error", "text": "repetido"}})
		for id, path := range map[string]string{"r1": "/nada", "r2": "/some", "r3": "/cancelado", "r4": "/ok"} {
			f.event(session, "Network.requestWillBeSent", map[string]any{"requestId": id, "request": map[string]any{"method": "GET", "url": path}})
		}
		f.event(session, "Network.responseReceived", map[string]any{"requestId": "r1", "type": "Fetch", "response": map[string]any{"status": 404, "url": "/nada"}})
		f.event(session, "Network.loadingFailed", map[string]any{"requestId": "r2", "errorText": "net::ERR_FAILED"})
		f.event(session, "Network.loadingFailed", map[string]any{"requestId": "r3", "errorText": "net::ERR_ABORTED", "canceled": true})
		f.event(session, "Network.loadingFinished", map[string]any{"requestId": "r4"})
		f.write(map[string]any{"sessionId": session, "method": "Page.windowOpen", "params": "não é um objeto"})
	case "/tagarela":
		for i := range maxLogs + 5 {
			log("log", map[string]any{"type": "number", "value": i})
		}
	}
	f.url[session] = raw
	f.event(session, "Network.responseReceived", map[string]any{"requestId": "d", "type": "Document", "frameId": "quadro", "response": map[string]any{"status": 200}})
	if u.Path != "/lenta" {
		f.event(session, "Page.frameStoppedLoading", map[string]any{"frameId": "quadro"})
	}
	return map[string]any{}, ""
}

// script responde no lugar de page.js: o alvo diz o que devolver.
func (f *fakeChromium) script(session string, p fakeParams) (map[string]any, string) {
	action, target := p.Arguments[0].Value, p.Arguments[1].Value
	value := map[string]any{}
	switch {
	case target == "#explode":
		return map[string]any{"exceptionDetails": map[string]any{"text": "Uncaught"}}, ""
	case target == "#falta":
		value["error"] = "nenhum elemento com o seletor #falta"
	case action == "read" && target == "#grande":
		value["text"] = strings.Repeat("<", protocol.MaxBrowserText)
		elements := make([]protocol.BrowserElement, 8000)
		for i := range elements {
			elements[i] = protocol.BrowserElement{Ref: "e1", Role: "button", Name: strings.Repeat("<", 20)}
		}
		value["elements"] = elements
	case action == "read":
		value["text"], value["elements"] = "Olá", []protocol.BrowserElement{{Ref: "e1", Role: "button", Name: "Entrar"}}
	case action == "type":
		value["done"] = target == "select"
	case action == "has", action == "hasText":
		value["ok"] = target != "#nunca"
	}
	return map[string]any{"result": map[string]any{"value": value}}, ""
}

// eventually espera cond valer.
func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); !cond(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal(what)
		}
	}
}

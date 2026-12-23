package protocol

import (
	"errors"
	"strings"
	"testing"
)

func TestPedidoDoNavegador(t *testing.T) {
	for name, c := range map[string]struct {
		req BrowserRequest
		ok  bool
	}{
		"abrir":                 {BrowserRequest{Action: BrowserOpen, URL: "http://localhost:3000/a?b=c"}, true},
		"abrir como celular":    {BrowserRequest{Action: BrowserOpen, URL: "https://example.com", Width: 390, Height: 844}, true},
		"arquivo local":         {BrowserRequest{Action: BrowserOpen, URL: "file:///etc/passwd"}, false},
		"página do navegador":   {BrowserRequest{Action: BrowserOpen, URL: "chrome://version"}, false},
		"javascript":            {BrowserRequest{Action: BrowserOpen, URL: "javascript:alert(1)"}, false},
		"com senha no endereço": {BrowserRequest{Action: BrowserOpen, URL: "http://ana:x@localhost/"}, false},
		"sem servidor":          {BrowserRequest{Action: BrowserOpen, URL: "http:///x"}, false},
		"endereço enorme":       {BrowserRequest{Action: BrowserOpen, URL: "http://localhost/" + strings.Repeat("a", maxBrowserURL)}, false},
		"janela enorme":         {BrowserRequest{Action: BrowserOpen, URL: "http://localhost", Width: MaxViewport + 1}, false},
		"janela mínima":         {BrowserRequest{Action: BrowserOpen, URL: "http://localhost", Height: MinViewport - 1}, false},
		"clicar em nada":        {BrowserRequest{Action: BrowserClick, Target: " "}, false},
		"digitar em nada":       {BrowserRequest{Action: BrowserType, Text: "x"}, false},
		"elemento enorme":       {BrowserRequest{Action: BrowserClick, Target: strings.Repeat("a", maxBrowserTarget+1)}, false},
		"texto enorme":          {BrowserRequest{Action: BrowserType, Target: "e1", Text: strings.Repeat("a", MaxBrowserInput+1)}, false},
		"limpar um campo":       {BrowserRequest{Action: BrowserType, Target: "e1"}, true},
		"esperar demais":        {BrowserRequest{Action: BrowserWait, Seconds: MaxBrowserWait + 1}, false},
		"ação inventada":        {BrowserRequest{Action: "eval"}, false},
	} {
		msg, err := NewBrowser("r1", "s1", c.req)
		if err != nil {
			t.Fatal(err)
		}
		got, err := msg.Browser()
		if (err == nil) != c.ok || (msg.Validate() == nil) != c.ok || c.ok && got != c.req || !c.ok && !errors.Is(err, ErrInvalidMessage) {
			t.Errorf("%s: %+v %v", name, got, err)
		}
	}
	if (BrowserRequest{Action: BrowserType, Target: "e1", Text: "\xff"}).Validate() == nil {
		t.Error("aceitou um texto que não é UTF-8")
	}
	for name, data := range map[string]string{"não é JSON": "{", "grande demais": `{"action":"read","text":"` + strings.Repeat("a", maxBrowserRequest) + `"}`} {
		if _, err := (ControlMessage{Type: TypeBrowser, Data: []byte(data)}).Browser(); !errors.Is(err, ErrInvalidMessage) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

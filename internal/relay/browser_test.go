package relay

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"remote-agents/internal/protocol"
)

func TestAcaoNoNavegador(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	srv, ts := newTestServer(t, 0)
	conn, _, err := websocket.Dial(ctx, wsURL(ts, "/v1/agent/connect"), authHeader(tok("sbx-1")))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseNow()
	conn.SetReadLimit(protocol.MaxWorkspaceData)
	if err := wsjson.Write(ctx, conn, protocol.NewHello("sbx-1", "teste", protocol.FeatureBrowser)); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return srv.Hub().Has("sbx-1") })
	go func() {
		for {
			var msg protocol.ControlMessage
			if wsjson.Read(ctx, conn, &msg) != nil {
				return
			}
			reply := protocol.NewReply(msg.RequestID, "", "")
			req, err := msg.Browser()
			switch {
			case err != nil || msg.Session != "s1":
				reply.Error, reply.ErrorCode = "pedido inesperado", protocol.ErrCodeInternal
			case req.Action == protocol.BrowserLogs:
				reply.Error, reply.ErrorCode = "sem memória", protocol.ErrCodeBrowserMemory
			case req.Action == protocol.BrowserRead:
				reply.Error, reply.ErrorCode = "nenhuma página aberta", protocol.ErrCodeBrowser
			default:
				reply.Data, _ = json.Marshal(protocol.BrowserReply{URL: req.URL, Title: "Loja"})
			}
			_ = wsjson.Write(ctx, conn, reply)
		}
	}()
	connectAgent(t, ctx, srv, ts, "sbx-velha")

	for name, c := range map[string]struct {
		sandbox, body string
		status        int
		want          string
	}{
		"abrir":                 {"sbx-1", `{"action":"open","url":"http://localhost:3000"}`, http.StatusOK, `"title":"Loja"`},
		"o que a página nega":   {"sbx-1", `{"action":"read"}`, http.StatusUnprocessableEntity, protocol.ErrCodeBrowser},
		"sem memória":           {"sbx-1", `{"action":"logs"}`, http.StatusUnprocessableEntity, protocol.ErrCodeBrowserMemory},
		"endereço recusado":     {"sbx-1", `{"action":"open","url":"file:///etc/passwd"}`, http.StatusBadRequest, codeInvalidRequest},
		"não é JSON":            {"sbx-1", `{`, http.StatusBadRequest, codeInvalidRequest},
		"grande demais":         {"sbx-1", `{"text":"` + strings.Repeat("a", maxBrowserBody) + `"}`, http.StatusBadRequest, codeInvalidRequest},
		"sandbox sem navegador": {"sbx-velha", `{"action":"read"}`, http.StatusConflict, codeSandboxOutdated},
	} {
		resp, body := doJSON(t, http.MethodPost, ts.URL+"/v1/sandboxes/"+c.sandbox+"/browser?session=s1", strings.NewReader(c.body))
		if resp.StatusCode != c.status || !strings.Contains(string(body), c.want) {
			t.Errorf("%s: %d %s", name, resp.StatusCode, body)
		}
	}
	if resp, _ := doJSON(t, http.MethodPost, ts.URL+"/v1/sandboxes/sbx-1/browser?session=a%20b", strings.NewReader(`{"action":"read"}`)); resp.StatusCode != http.StatusBadRequest {
		t.Errorf("sessão inválida: %d", resp.StatusCode)
	}
}

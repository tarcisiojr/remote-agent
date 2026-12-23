package relay

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"remote-agents/internal/protocol"
)

const attachmentPath = "/v1/sandboxes/sbx-1/sessions/s1/attachments"

// serveAttachments é um agentd que atende os anexos: send escreve o fluxo de um deles.
func serveAttachments(t *testing.T, features []string, send func(context.Context, *websocket.Conn)) string {
	t.Helper()
	ctx := testCtx(t)
	srv, ts := newTestServer(t, 200*time.Millisecond)
	control, _, err := websocket.Dial(ctx, wsURL(ts, "/v1/agent/connect"), authHeader(tok("sbx-1")))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { control.CloseNow() })
	if err := wsjson.Write(ctx, control, protocol.NewHello("sbx-1", "teste", features...)); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return srv.Hub().Has("sbx-1") })
	go func() {
		for {
			var msg protocol.ControlMessage
			if wsjson.Read(ctx, control, &msg) != nil {
				return
			}
			if msg.Type == protocol.TypeAttachments {
				reply := protocol.NewReply(msg.RequestID, msg.Session, "")
				reply.Data = []byte(`[{"id":"` + msg.SessionCreatedAt.Format(time.RFC3339Nano) + `"}]`)
				_ = wsjson.Write(ctx, control, reply)
				continue
			}
			if send == nil {
				continue
			}
			stream, _, err := websocket.Dial(ctx, wsURL(ts, "/v1/agent/streams/"+msg.StreamID), authHeader(tok("sbx-1")))
			if err != nil {
				return
			}
			send(ctx, stream)
			_ = stream.CloseNow()
		}
	}()
	return ts.URL + attachmentPath
}

var knowsAttachments = []string{protocol.FeatureAttachments}

func TestListaDeAnexosPeloRelay(t *testing.T) {
	born := "2026-01-02T03:04:05Z"
	base := serveAttachments(t, knowsAttachments, nil)
	resp, body := doJSON(t, http.MethodGet, base+"?born="+born, nil)
	if resp.StatusCode != http.StatusOK || string(body) != `[{"id":"`+born+`"}]` {
		t.Errorf("lista: %d %s", resp.StatusCode, body)
	}
	for _, u := range []string{base, base + "?born=ontem", base + "/a.txt", base + "/%2e%2e%2fx?born=" + born, strings.Replace(base, "/s1/", "/S1/", 1) + "?born=" + born} {
		if resp, body := doJSON(t, http.MethodGet, u, nil); resp.StatusCode != http.StatusBadRequest {
			t.Errorf("%s: %d %s", u, resp.StatusCode, body)
		}
	}
	if resp, body := doJSON(t, http.MethodGet, base+"/a.txt?born="+born, nil); resp.StatusCode != http.StatusGatewayTimeout || errorCode(t, body) != codeAgentTimeout {
		t.Errorf("sem o fluxo: %d %s", resp.StatusCode, body)
	}
	root := strings.TrimSuffix(base, attachmentPath)
	if resp, body := doJSON(t, http.MethodGet, root+"/v1/sandboxes", nil); resp.StatusCode != http.StatusOK || !strings.Contains(string(body), `"attachments":true`) {
		t.Errorf("a capacidade na lista: %d %s", resp.StatusCode, body)
	}
	old := serveAttachments(t, nil, nil)
	for _, u := range []string{old, old + "/a.txt"} {
		if resp, body := doJSON(t, http.MethodGet, u+"?born="+born, nil); resp.StatusCode != http.StatusConflict || errorCode(t, body) != codeSandboxOutdated {
			t.Errorf("agentd antigo, %s: %d %s", u, resp.StatusCode, body)
		}
	}
}

// Quem baixa recebe o anexo inteiro ou uma falha: nunca um pedaço que pareça inteiro.
func TestAnexoInteiroOuFalha(t *testing.T) {
	size := func(ctx context.Context, c *websocket.Conn, n int64) {
		_ = wsjson.Write(ctx, c, protocol.UploadControl{Type: protocol.TypeAttachmentSize, Size: n})
	}
	data := func(ctx context.Context, c *websocket.Conn, s string) {
		_ = c.Write(ctx, websocket.MessageBinary, []byte(s))
	}
	end := func(ctx context.Context, c *websocket.Conn) {
		_ = wsjson.Write(ctx, c, protocol.UploadControl{Type: protocol.TypeEOF})
		_ = c.Close(websocket.StatusNormalClosure, "")
	}
	for name, c := range map[string]struct {
		send   func(context.Context, *websocket.Conn)
		status int
		body   string
		cut    bool
	}{
		"inteiro": {func(ctx context.Context, c *websocket.Conn) {
			size(ctx, c, 6)
			data(ctx, c, "bom ")
			data(ctx, c, "ok")
			end(ctx, c)
		}, 200, "bom ok", false},
		"vazio":          {func(ctx context.Context, c *websocket.Conn) { size(ctx, c, 0); end(ctx, c) }, 200, "", false},
		"não existe":     {func(_ context.Context, c *websocket.Conn) { _ = c.Close(protocol.StatusAttachmentNotFound, "") }, 404, "", false},
		"caiu no começo": {func(_ context.Context, c *websocket.Conn) { _ = c.CloseNow() }, 502, "", false},
		"sem o tamanho":  {func(ctx context.Context, c *websocket.Conn) { data(ctx, c, "x") }, 502, "", false},
		"grande demais":  {func(ctx context.Context, c *websocket.Conn) { size(ctx, c, protocol.MaxUploadSize+1) }, 502, "", false},
		"caiu no meio": {func(ctx context.Context, c *websocket.Conn) {
			size(ctx, c, 100_000)
			data(ctx, c, strings.Repeat("a", 50_000))
			_ = c.CloseNow()
		}, 200, "", true},
		"fim cedo": {func(ctx context.Context, c *websocket.Conn) {
			size(ctx, c, 100_000)
			data(ctx, c, strings.Repeat("a", 50_000))
			end(ctx, c)
		}, 200, "", true},
	} {
		t.Run(name, func(t *testing.T) {
			resp, err := http.Get(serveAttachments(t, knowsAttachments, c.send) + "/a.txt?born=2026-01-02T03:04:05Z")
			if err != nil {
				if !c.cut {
					t.Fatal(err)
				}
				return // nem o cabeçalho saiu
			}
			defer resp.Body.Close()
			body, err := io.ReadAll(resp.Body)
			if resp.StatusCode != c.status || (err != nil) != c.cut {
				t.Fatalf("%d, %d bytes, %v", resp.StatusCode, len(body), err)
			}
			if c.status == http.StatusOK && !c.cut && string(body) != c.body {
				t.Errorf("%q", body)
			}
		})
	}
	// Mais que o anunciado não passa do tamanho.
	url := serveAttachments(t, knowsAttachments, func(ctx context.Context, c *websocket.Conn) { size(ctx, c, 2); data(ctx, c, "abc"); end(ctx, c) })
	if resp, err := http.Get(url + "/a.txt?born=2026-01-02T03:04:05Z"); err == nil {
		if body, err := io.ReadAll(resp.Body); err == nil {
			t.Errorf("a mais: %q", body)
		}
		resp.Body.Close()
	}
}

package agentd

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"remote-agents/internal/agentd/browser"
	"remote-agents/internal/protocol"
)

func TestNavegadorPeloRelay(t *testing.T) {
	srv, ts := startRelay(t)
	cfg := testConfig(t, ts)
	cfg.Browser = func(_ context.Context, session string, req protocol.BrowserRequest) (json.RawMessage, error) {
		switch req.Action {
		case protocol.BrowserRead:
			return nil, &browser.Error{Code: protocol.ErrCodeBrowser, Message: "nenhuma página aberta"}
		case protocol.BrowserLogs:
			return nil, errors.New("falha de dentro")
		}
		return json.Marshal(protocol.BrowserReply{Title: session + " " + req.URL})
	}
	startAgentWith(t, srv, cfg, newFakeSessions("s1"), nil)
	for body, want := range map[string]string{
		`{"action":"open","url":"http://localhost/"}`: "200 " + `{"title":"s1 http://localhost/"}`,
		`{"action":"read"}`:                           "422 nenhuma página aberta",
		`{"action":"logs"}`:                           "502 falha de dentro",
	} {
		req, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, ts.URL+"/v1/sandboxes/sbx-1/browser?session=s1", strings.NewReader(body))
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		data, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		status, text, _ := strings.Cut(want, " ")
		if !strings.HasPrefix(resp.Status, status) || !strings.Contains(string(data), text) {
			t.Errorf("%s: %s %s", body, resp.Status, data)
		}
	}
}

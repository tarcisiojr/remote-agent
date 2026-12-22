package relayclient

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"remote-agents/internal/logging"
)

func TestNumeroDoPedidoSegueAoRelay(t *testing.T) {
	const id = "0b9f1b1e-6f0a-4f5e-9c3b-2f8f0f1f2a3b"
	var got []string
	relay := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = append(got, r.Header.Get(logging.RequestIDHeader))
		_, _ = w.Write([]byte("{}"))
	}))
	defer relay.Close()
	c, err := New(relay.URL, "tok", "")
	if err != nil {
		t.Fatal(err)
	}
	ctx := logging.WithRequestID(context.Background(), id)
	if err := c.SendInput(ctx, "sbx-1", "s1", "x"); err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequestWithContext(ctx, http.MethodPost, "/api/v1/x", nil)
	r.Header.Set(logging.RequestIDHeader, "forjado\nmsg=x")
	c.ServeHTTP(httptest.NewRecorder(), r)
	_, _ = c.DialPort(ctx, "sbx-1", 80) // recusada, mas o pedido chegou
	if len(got) != 3 || got[0] != id || got[1] != id || got[2] != id {
		t.Errorf("números recebidos: %q", got)
	}
}

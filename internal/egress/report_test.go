package egress

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"remote-agents/internal/protocol"
)

// limitedPlane finge o control plane, que recusa um corpo acima de limit.
func limitedPlane(t *testing.T, limit int64) (PolicySource, *[]protocol.EgressSync) {
	t.Helper()
	var received []protocol.EgressSync
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body protocol.EgressSync
		err := json.NewDecoder(http.MaxBytesReader(w, r.Body, limit)).Decode(&body)
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			http.Error(w, "grande demais", http.StatusRequestEntityTooLarge)
			return
		}
		received = append(received, body)
		_ = json.NewEncoder(w).Encode(protocol.EgressPolicy{Allow: []string{"pypi.org"}})
	}))
	t.Cleanup(ts.Close)
	return PolicySource{URL: ts.URL, Token: "segredo"}, &received
}

// Uma sandbox não pode impedir que a política chegue, qualquer que seja o nome que peça.
func TestNomeGiganteNaoTravaASincronia(t *testing.T) {
	src, received := limitedPlane(t, 64<<10)
	p := New(ParseAllowlist("ghcr.io"), quiet)
	for _, host := range []string{strings.Repeat("a", 600<<10) + ".example", strings.Repeat("a.", 5000) + "example", "a\x00b.example", "evil.example"} {
		p.decide(t.Context(), "10.0.0.7:1234", host+":443", "443")
	}
	if err := p.syncOnce(context.Background(), src); err != nil {
		t.Fatalf("a política não chegou: %v", err)
	}
	if p.allowlist().Allowed("ghcr.io") || !p.allowlist().Allowed("pypi.org") {
		t.Fatal("a política nova não vale")
	}
	if got := (*received)[0].Blocked; len(got) != 1 || got[0].Host != "evil.example" {
		t.Fatalf("recusas enviadas: %+v", got)
	}
}

// Se ainda assim o relato não couber, ele se perde, e a política chega.
func TestRelatoQueNaoCabeNaoSeguraAPolitica(t *testing.T) {
	src, received := limitedPlane(t, 200)
	p := New(ParseAllowlist("ghcr.io"), quiet)
	for _, host := range []string{"a.example", "b.example", "c.example"} {
		p.decide(t.Context(), "10.0.0.7:1234", host+":443", "443")
	}
	for range 2 {
		if err := p.syncOnce(context.Background(), src); err != nil {
			t.Fatalf("a política não chegou: %v", err)
		}
	}
	if !p.allowlist().Allowed("pypi.org") || len(*received) != 2 || len((*received)[0].Blocked) != 0 {
		t.Fatalf("recebido: %+v", *received)
	}
}

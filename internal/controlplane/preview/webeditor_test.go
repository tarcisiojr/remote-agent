package preview

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/protocol"
)

const editorHost = "wed-a-13337.preview.localhost:8090"

// newEditorHarness atende o editor wed-a, da Ana; deny é a resposta da conferência.
func newEditorHarness(t *testing.T, app http.Handler) (*harness, *http.Cookie) {
	t.Helper()
	h := newHarness(t, app)
	h.p.cfg.Platform = "http://plataforma"
	h.p.UseEditors(func(_ context.Context, v Visitor, id string) error {
		h.checks++
		if v != (Visitor{"u-ana", "lgn-1"}) || id != "wed-a" {
			return cp.ErrNotFound
		}
		return h.deny
	})
	return h, h.enter(t, "u-ana", "wed-a", protocol.WebEditorPort)
}

func (h *harness) ask(host, path string, cookie *http.Cookie, header map[string]string) *http.Response {
	r := httptest.NewRequest(http.MethodGet, "http://"+host+path, nil)
	if cookie != nil {
		r.AddCookie(cookie)
	}
	for k, v := range header {
		r.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	h.p.ServeHTTP(w, r)
	return w.Result()
}

func text(resp *http.Response) string {
	data, _ := io.ReadAll(resp.Body)
	return string(data)
}

func TestEditorTemEnderecoSoDele(t *testing.T) {
	h, cookie := newEditorHarness(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "editor em "+r.Host)
	}))
	if resp := h.ask(editorHost, "/", cookie, nil); resp.StatusCode != http.StatusOK || text(resp) != "editor em localhost:13337" || h.relay.got[0] != "wed-a:13337" {
		t.Fatalf("a dona: %d, pelo Relay %v", resp.StatusCode, h.relay.got)
	}
	// O cookie dele não serve em outro endereço, e o de outro não serve nele.
	other := h.enter(t, "u-ana", "sbx-a", 13337)
	for name, c := range map[string]struct {
		host   string
		cookie *http.Cookie
	}{
		"em outro editor":         {"wed-b-13337.preview.localhost:8090", cookie},
		"no preview da sandbox":   {"sbx-a-13337.preview.localhost:8090", cookie},
		"o do preview da sandbox": {editorHost, other},
		"sem cookie":              {editorHost, nil},
	} {
		if resp := h.ask(c.host, "/", c.cookie, nil); resp.StatusCode != http.StatusUnauthorized {
			t.Errorf("%s: %d", name, resp.StatusCode)
		}
	}
	if resp := h.ask("wed-a-3000.preview.localhost:8090", "/", cookie, nil); resp.StatusCode != http.StatusNotFound {
		t.Errorf("outra porta do ambiente dele: %d", resp.StatusCode)
	}
	resp := h.ask(editorHost, "/", nil, map[string]string{"Sec-Fetch-Mode": "navigate"})
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "http://plataforma/api/v1/web-editors/wed-a/open" {
		t.Errorf("quem chega sem o cookie passa pela plataforma: %d %v", resp.StatusCode, resp.Header)
	}
}

func TestOutraPaginaNaoUsaOEditor(t *testing.T) {
	h, cookie := newEditorHarness(t, http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	for name, header := range map[string]map[string]string{
		"um preview":            {"Origin": "http://sbx-a-3000.preview.localhost:8090"},
		"a plataforma":          {"Origin": "http://plataforma"},
		"um quadro de fora":     {"Sec-Fetch-Site": "same-site", "Sec-Fetch-Mode": "navigate", "Sec-Fetch-Dest": "iframe"},
		"uma página sem origem": {"Origin": "null"},
	} {
		if resp := h.ask(editorHost, "/", cookie, header); resp.StatusCode != http.StatusForbidden {
			t.Errorf("%s: %d", name, resp.StatusCode)
		}
	}
	if resp := h.ask(editorHost, "/", cookie, map[string]string{"Origin": "http://" + editorHost}); resp.StatusCode != http.StatusOK {
		t.Errorf("a do próprio editor: %d", resp.StatusCode)
	}
}

func TestEditorDizPorQueNaoAbre(t *testing.T) {
	h, cookie := newEditorHarness(t, http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	for name, c := range map[string]struct {
		err    error
		status int
		says   string
	}{
		"a regra":        {&cp.WebEditorOffError{Origin: cp.FromOrganization}, http.StatusForbidden, "não deixa abrir o editor no navegador"},
		"encerrado":      {&cp.WebEditorEndedError{Why: "faltou memória"}, http.StatusGone, "encerrado: faltou memória. O que você salvou continua"},
		"não é dela":     {cp.ErrNotFound, http.StatusForbidden, "não é seu"},
		"iniciando":      {cp.ErrConflict, http.StatusConflict, "não está pronto"},
		"sem resposta":   {errors.New("banco fora"), http.StatusServiceUnavailable, "Tente de novo"},
		"login acabou":   {cp.ErrLoginEnded, http.StatusUnauthorized, "pela plataforma"},
		"fora da tomada": {nil, http.StatusBadGateway, "O editor não respondeu"},
	} {
		h.deny, h.relay.err = c.err, errors.New("sem conexão")
		h.p.Recheck() // esquece a resposta anterior
		resp := h.ask(editorHost, "/", cookie, nil)
		if body := text(resp); resp.StatusCode != c.status || !strings.Contains(body, c.says) {
			t.Errorf("%s: %d %s", name, resp.StatusCode, body)
		}
	}
	h.p.UseEditors(nil)
	if resp := h.ask(editorHost, "/", cookie, nil); resp.StatusCode != http.StatusNotFound {
		t.Errorf("sem editores: %d", resp.StatusCode)
	}
}

// O navegador guarda os arquivos do editor, e nunca o código da pessoa.
func TestNavegadorNaoGuardaOCodigo(t *testing.T) {
	h, cookie := newEditorHarness(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Cache-Control", "public, max-age=31536000")
	}))
	for path, kept := range map[string]bool{
		"/": false, "/stable-1/static/out/vs/code.js": true, "/stable-1/vscode-remote-resource?path=/x/main.go": false,
		"/vscode-remote-resource/static/x": false,
	} {
		if got := h.ask(editorHost, path, cookie, nil).Header.Get("Cache-Control"); (got != "no-store") != kept {
			t.Errorf("%s: %s", path, got)
		}
	}
}

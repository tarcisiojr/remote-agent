package egress

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"path"
	"strings"

	"remote-agents/internal/protocol"
)

const (
	goProxyHost = "proxy.golang.org"
	// O proxy do Go guarda os arquivos maiores aqui. O domínio serve qualquer
	// bucket do Google, inclusive para envio: por isso não entra na allowlist.
	goStorageHost = "storage.googleapis.com"
	goStoragePath = "/proxy-golang-org-prod/"
)

var errRedirect = errors.New("redirecionamento para fora do espelho")

// handleGo busca um módulo em nome da sandbox. Ela só escolhe o caminho: nada do
// que envia além dele (corpo, cabeçalhos, parâmetros) sai daqui. A integridade é
// conferida pelo próprio Go, com o go.sum e o sum.golang.org.
func (p *Proxy) handleGo(w http.ResponseWriter, r *http.Request) {
	file := strings.TrimPrefix(r.URL.Path, strings.TrimSuffix(protocol.GoProxyPath, "/"))
	v := p.decide(r.Context(), r.RemoteAddr, goProxyHost, "443")
	if v.denied != "" {
		p.deny(w, r, v)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "o espelho de módulos é só de leitura", http.StatusMethodNotAllowed)
		return
	}
	if r.URL.RawQuery != "" || path.Clean(file) != file {
		http.Error(w, "caminho de módulo inválido", http.StatusBadRequest)
		return
	}
	target := url.URL{Scheme: "https", Host: goProxyHost, Path: file}
	f, done := p.start(r.Context(), v)
	defer done()
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	f.onCut(cancel)
	out, err := http.NewRequestWithContext(ctx, r.Method, target.String(), nil)
	if err != nil {
		http.Error(w, "caminho de módulo inválido", http.StatusBadRequest)
		return
	}
	resp, err := p.goClient.Do(out)
	if inside, ok := errors.AsType[*addressError](err); ok {
		p.denyAddress(w, r, v, inside)
		return
	}
	if err != nil {
		p.decided(DecisionUpstreamError)
		p.Log.Warn("egress: falha no espelho de módulos Go", "caminho", file, "erro", err)
		http.Error(w, "falha ao buscar o módulo", http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()
	p.decided(DecisionAllowed)
	p.Log.Info("egress permitido", "destino", goProxyHost, "origem", r.RemoteAddr, "modulo", file)
	for _, h := range []string{"Content-Type", "Content-Length", "Last-Modified", "Etag"} {
		if v := resp.Header.Get(h); v != "" {
			w.Header().Set(h, v)
		}
	}
	w.WriteHeader(resp.StatusCode)
	_, _ = io.Copy(w, resp.Body)
	f.abortIfCut()
}

func checkGoRedirect(req *http.Request, via []*http.Request) error {
	if len(via) > 3 || req.URL.Scheme != "https" || req.URL.Host != goStorageHost || !strings.HasPrefix(path.Clean(req.URL.Path)+"/", goStoragePath) {
		return errRedirect
	}
	return nil
}

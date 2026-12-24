package googlechat

import (
	"bytes"
	"cmp"
	"io"
	"net/http"
	"sync"
	"time"
)

const (
	// keysEvery é o menor intervalo entre duas buscas das chaves do Google, e keysRetry, o
	// de depois de uma que falhou. Ele publica uma chave nova bem antes de usá-la.
	keysEvery = time.Minute
	keysRetry = 5 * time.Second
	maxKeys   = 1 << 20
)

// fewer repete a última resposta em vez de buscar as chaves de novo: um token forjado, de
// quem ainda não provou nada, faz a biblioteca buscá-las a cada pedido.
type fewer struct {
	next http.RoundTripper
	now  func() time.Time

	mu     sync.Mutex
	until  time.Time
	status int
	body   []byte
	err    error
}

func (f *fewer) RoundTrip(r *http.Request) (*http.Response, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.until.IsZero() || !f.now().Before(f.until) {
		f.status, f.body, f.err = f.fetch(r)
		wait := keysEvery
		if f.err != nil || f.status != http.StatusOK {
			wait = keysRetry
		}
		f.until = f.now().Add(wait)
	}
	if f.err != nil {
		return nil, f.err
	}
	return &http.Response{
		StatusCode: f.status, Status: http.StatusText(f.status), Proto: "HTTP/1.1", ProtoMajor: 1, ProtoMinor: 1,
		Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(bytes.NewReader(f.body)), Request: r,
	}, nil
}

func (f *fewer) fetch(r *http.Request) (int, []byte, error) {
	resp, err := cmp.Or(f.next, http.DefaultTransport).RoundTrip(r)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxKeys))
	return resp.StatusCode, body, err
}

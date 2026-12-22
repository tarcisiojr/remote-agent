package secrets

import (
	"context"
	"errors"
	"net/http"
	"strings"
)

// WatchRenewals avisa done do resultado de cada renovação do token. Chame antes
// de KeepRenewed, que só conta as falhas a quem o chamou.
func (v *Vault) WatchRenewals(done func(ok bool)) {
	next := v.client.Transport
	if next == nil {
		next = http.DefaultTransport
	}
	v.client.Transport = roundTripper(func(r *http.Request) (*http.Response, error) {
		resp, err := next.RoundTrip(r)
		if strings.HasSuffix(r.URL.Path, "/auth/token/renew-self") && !errors.Is(err, context.Canceled) {
			done(err == nil && resp.StatusCode < http.StatusMultipleChoices)
		}
		return resp, err
	})
}

type roundTripper func(*http.Request) (*http.Response, error)

func (f roundTripper) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

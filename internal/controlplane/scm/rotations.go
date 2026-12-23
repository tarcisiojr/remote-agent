package scm

import (
	"context"
	"encoding/base64"
	"net/http"
	"strings"
	"sync/atomic"
)

// Renewer responde pelo token que o servidor acabou de recusar com 401: devolve o
// que vale agora no lugar dele, ou vazio se não há outro. O erro é para quem fez o
// pedido, no lugar do 401: a conta do token parou, e só o dono a conecta de novo.
type Renewer func(ctx context.Context, token string) (string, error)

// Rotations leva o token novo a quem ainda usa o anterior. O servidor recusa o
// anterior na hora da troca, ou antes de ele vencer, se a pessoa o revogou.
type Rotations struct{ renewer atomic.Pointer[Renewer] }

// NewRotations cria o Rotations. Até Use, nenhum token tem outro no lugar.
func NewRotations() *Rotations { return &Rotations{} }

// Use diz quem responde pelos tokens recusados.
func (r *Rotations) Use(renewer Renewer) { r.renewer.Store(&renewer) }

// Transport repete uma vez, com o token novo, o pedido recusado com 401. O pedido
// vai ao mesmo endereço. Um corpo que já foi enviado e não se relê não se repete.
func (r *Rotations) Transport(next http.RoundTripper) http.RoundTripper {
	if next == nil {
		next = http.DefaultTransport
	}
	return retryRenewed{r, next}
}

type retryRenewed struct {
	rotations *Rotations
	next      http.RoundTripper
}

// underneath é o transporte que faz a conexão, por baixo da troca de tokens.
func underneath(rt http.RoundTripper) http.RoundTripper {
	if t, ok := rt.(retryRenewed); ok {
		return t.next
	}
	return rt
}

// StoppedError leva o erro do Renewer através do cliente HTTP.
type StoppedError struct{ Err error }

func (e *StoppedError) Error() string { return e.Err.Error() }
func (e *StoppedError) Unwrap() error { return e.Err }

func (t retryRenewed) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := t.next.RoundTrip(req)
	renewer := t.rotations.renewer.Load()
	if err != nil || resp.StatusCode != http.StatusUnauthorized || renewer == nil {
		return resp, err
	}
	token, write := bearer(req.Header.Get("Authorization"))
	if token == "" {
		return resp, nil
	}
	token, err = (*renewer)(req.Context(), token)
	if err != nil {
		_ = resp.Body.Close()
		return nil, &StoppedError{err}
	}
	empty := req.Body == nil || req.Body == http.NoBody
	if token == "" || !empty && req.GetBody == nil {
		return resp, nil
	}
	again := req.Clone(req.Context())
	again.Header.Set("Authorization", write(token))
	if !empty {
		if again.Body, err = req.GetBody(); err != nil {
			return resp, nil //nolint:nilerr // vale a primeira resposta
		}
	}
	_ = resp.Body.Close()
	return t.next.RoundTrip(again)
}

// bearer é o token de um cabeçalho Authorization e como escrever outro no lugar.
func bearer(header string) (token string, write func(string) string) {
	if token, ok := strings.CutPrefix(header, "Bearer "); ok {
		return token, func(token string) string { return "Bearer " + token }
	}
	encoded, ok := strings.CutPrefix(header, "Basic ")
	if !ok {
		return "", nil
	}
	pair, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return "", nil
	}
	user, token, _ := strings.Cut(string(pair), ":")
	return token, func(token string) string {
		return "Basic " + base64.StdEncoding.EncodeToString([]byte(user+":"+token))
	}
}

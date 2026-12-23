package scm

import (
	"crypto/sha256"
	"encoding/base64"
	"net/http"
	"strings"
	"sync"
	"time"
)

// rotationMemory é por quanto tempo um token trocado ainda leva ao novo: o que
// dura o trabalho que o leu antes da troca.
const rotationMemory = 30 * time.Minute

// Rotations lembra os tokens que acabaram de ser renovados. O servidor recusa o
// anterior na hora, e quem o leu um instante antes (uma revisão, um clone)
// receberia um 401 sem culpa. Só guarda o hash do antigo.
type Rotations struct {
	mu   sync.Mutex
	next map[[32]byte]rotation
	now  func() time.Time
}

type rotation struct {
	token string
	until time.Time
}

// NewRotations cria a memória das trocas.
func NewRotations() *Rotations {
	return &Rotations{next: map[[32]byte]rotation{}, now: time.Now}
}

// Replaced registra que o token passou a ser outro. Os que levavam a ele seguem
// até o novo.
func (r *Rotations) Replaced(old, token string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	now := r.now()
	for key, to := range r.next {
		switch {
		case !to.until.After(now):
			delete(r.next, key)
		case to.token == old:
			r.next[key] = rotation{token, to.until}
		}
	}
	r.next[sha256.Sum256([]byte(old))] = rotation{token, now.Add(rotationMemory)}
}

// Forget esquece os caminhos que levam ao token: a conta foi desconectada.
func (r *Rotations) Forget(token string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for key, to := range r.next {
		if to.token == token {
			delete(r.next, key)
		}
	}
}

func (r *Rotations) current(token string) (string, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	to, ok := r.next[sha256.Sum256([]byte(token))]
	return to.token, ok && to.until.After(r.now())
}

// Transport repete uma vez, com o token novo, o pedido recusado com 401 por ter
// levado um que acabou de ser trocado. O pedido vai ao mesmo endereço.
func (r *Rotations) Transport(next http.RoundTripper) http.RoundTripper {
	if next == nil {
		next = http.DefaultTransport
	}
	return retryRotated{r, next}
}

type retryRotated struct {
	rotations *Rotations
	next      http.RoundTripper
}

func (t retryRotated) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := t.next.RoundTrip(req)
	if err != nil || resp.StatusCode != http.StatusUnauthorized {
		return resp, err
	}
	header, ok := t.rotations.renewed(req.Header.Get("Authorization"))
	empty := req.Body == nil || req.Body == http.NoBody
	if !ok || !empty && req.GetBody == nil {
		return resp, nil
	}
	again := req.Clone(req.Context())
	again.Header.Set("Authorization", header)
	if !empty {
		if again.Body, err = req.GetBody(); err != nil {
			return resp, nil //nolint:nilerr // vale a primeira resposta
		}
	}
	_ = resp.Body.Close()
	return t.next.RoundTrip(again)
}

// renewed é o cabeçalho Authorization com o token novo, se o dele foi trocado.
func (r *Rotations) renewed(header string) (string, bool) {
	if token, ok := strings.CutPrefix(header, "Bearer "); ok {
		token, ok = r.current(token)
		return "Bearer " + token, ok
	}
	encoded, ok := strings.CutPrefix(header, "Basic ")
	if !ok {
		return "", false
	}
	pair, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return "", false
	}
	user, token, _ := strings.Cut(string(pair), ":")
	token, ok = r.current(token)
	return "Basic " + base64.StdEncoding.EncodeToString([]byte(user+":"+token)), ok
}

package relay

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"sync"
	"time"

	"remote-agents/internal/agenttoken"
)

// Quando um Relay assume, todas as sandboxes voltam juntas, e cada uma pergunta algo ao
// control plane: se o token do ambiente vale, quais são as variáveis e o perfil. As que
// passam do limite esperam a vez, em vez de o derrubarem.
//
// O lugar é de todas, então nenhuma o segura por conta própria: o que ela tem a enviar é lido
// antes, e ele volta assim que o control plane responde, sem esperar que ela leia a resposta.
const (
	crowdMax  = 64 // ao mesmo tempo, de todas as sandboxes
	crowdEach = 2  // de uma só; as outras dela esperam sem disputar os lugares
	crowdLine = 32 // de uma só, atendidas ou esperando
	crowdWait = 20 * time.Second

	// askLimit é quanto a sandbox tem para enviar o pedido, e o control plane, para responder.
	askLimit = 10 * time.Second
	// maxAskBody limita o que ela envia: só o resultado de um perfil aplicado.
	maxAskBody = 64 << 10
)

var errCrowded = errors.New("muitos pedidos ao mesmo tempo; tente de novo")

// crowd limita os pedidos simultâneos.
type crowd struct {
	slots chan struct{}
	each  int
	line  int
	wait  time.Duration

	mu  sync.Mutex
	now map[string]*party
}

// party são os pedidos de uma sandbox.
type party struct {
	slots chan struct{}
	size  int // atendidos ou esperando
}

func newCrowd(limit, each, line int, wait time.Duration) *crowd {
	return &crowd{slots: make(chan struct{}, limit), each: each, line: line, wait: wait, now: map[string]*party{}}
}

// enter espera um lugar para a sandbox. Chame leave ao terminar; repetir não faz nada.
func (c *crowd) enter(ctx context.Context, sandboxID string) (leave func(), err error) {
	c.mu.Lock()
	p := c.now[sandboxID]
	if p == nil {
		p = &party{slots: make(chan struct{}, c.each)}
		c.now[sandboxID] = p
	}
	if p.size >= c.line {
		c.mu.Unlock()
		return nil, errCrowded
	}
	p.size++
	c.mu.Unlock()
	gone := func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		if p.size--; p.size == 0 {
			delete(c.now, sandboxID)
		}
	}
	late := time.NewTimer(c.wait)
	defer late.Stop()
	take := func(slots chan struct{}) error {
		select {
		case slots <- struct{}{}:
			return nil
		case <-late.C:
			return errCrowded
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	// Primeiro o lugar entre os da própria sandbox: assim ela só disputa o comum com poucos.
	if err := take(p.slots); err != nil {
		gone()
		return nil, err
	}
	if err := take(c.slots); err != nil {
		<-p.slots
		gone()
		return nil, err
	}
	return sync.OnceFunc(func() { <-c.slots; <-p.slots; gone() }), nil
}

// ask leva ao control plane um pedido que disputa lugar com os das outras sandboxes.
func (s *Server) ask(w http.ResponseWriter, r *http.Request, claims agenttoken.Claims) {
	cut := s.revoked.last(claims.SandboxID)
	if err := receive(w, r); err != nil {
		writeError(w, http.StatusBadRequest, codeInvalidRequest, "pedido inválido")
		return
	}
	leave, err := s.asking.enter(r.Context(), claims.SandboxID)
	if err != nil {
		refuse(w, err)
		return
	}
	defer leave()
	if !s.revoked.last(claims.SandboxID).Equal(cut) || s.revoked.covers(claims) {
		refuse(w, errDenied) // o acesso acabou durante a espera
		return
	}
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	late := time.AfterFunc(askLimit, cancel)
	s.platform.ServeHTTP(&answered{ResponseWriter: w, done: func() { late.Stop(); leave() }}, r.WithContext(ctx))
}

// receive lê o pedido inteiro, com tamanho e prazo. Um GET não tem corpo: o que vier é
// ignorado, e não pode fazer o control plane esperar por ele.
func receive(w http.ResponseWriter, r *http.Request) error {
	if r.Method == http.MethodGet {
		r.Body, r.ContentLength, r.TransferEncoding = http.NoBody, 0, nil
		return nil
	}
	conn := http.NewResponseController(w)
	if err := conn.SetReadDeadline(time.Now().Add(askLimit)); err != nil {
		return err
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxAskBody))
	if err != nil {
		return err
	}
	r.Body, r.ContentLength, r.TransferEncoding = io.NopCloser(bytes.NewReader(body)), int64(len(body)), nil
	return conn.SetReadDeadline(time.Time{})
}

// answered avisa quando o control plane respondeu. Entregar a resposta à sandbox fica fora.
type answered struct {
	http.ResponseWriter
	done func()
}

func (a *answered) WriteHeader(status int) {
	if status >= http.StatusOK {
		a.done()
	}
	a.ResponseWriter.WriteHeader(status)
}

func (a *answered) Unwrap() http.ResponseWriter { return a.ResponseWriter }

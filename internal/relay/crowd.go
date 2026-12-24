package relay

import (
	"context"
	"errors"
	"sync"
	"time"
)

// Quando um Relay assume, todas as sandboxes voltam juntas, e cada uma pergunta algo ao
// control plane: se o token do ambiente vale, quais são as variáveis e o perfil. As que
// passam do limite esperam a vez, em vez de o derrubarem.
const (
	crowdMax  = 64 // ao mesmo tempo, de todas as sandboxes
	crowdEach = 4  // de uma só, para ela não ocupar o lugar das outras
	crowdWait = 20 * time.Second
)

var errCrowded = errors.New("muitas sandboxes voltando ao mesmo tempo; tente de novo")

// crowd limita os pedidos simultâneos.
type crowd struct {
	slots chan struct{}
	each  int
	wait  time.Duration

	mu  sync.Mutex
	now map[string]int // por sandbox, atendidos ou esperando
}

func newCrowd(limit, each int, wait time.Duration) *crowd {
	return &crowd{slots: make(chan struct{}, limit), each: each, wait: wait, now: map[string]int{}}
}

// enter espera um lugar para a sandbox. Chame leave ao terminar.
func (c *crowd) enter(ctx context.Context, sandboxID string) (leave func(), err error) {
	c.mu.Lock()
	if c.now[sandboxID] >= c.each {
		c.mu.Unlock()
		return nil, errCrowded
	}
	c.now[sandboxID]++
	c.mu.Unlock()
	gone := func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		if c.now[sandboxID]--; c.now[sandboxID] == 0 {
			delete(c.now, sandboxID)
		}
	}
	late := time.NewTimer(c.wait)
	defer late.Stop()
	select {
	case c.slots <- struct{}{}:
		return func() { <-c.slots; gone() }, nil
	case <-late.C:
		err = errCrowded
	case <-ctx.Done():
		err = ctx.Err()
	}
	gone()
	return nil, err
}

package editor

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/coder/websocket"

	cp "remote-agents/internal/controlplane"
)

const (
	// maxFrame é o maior quadro aceito: o mesmo limite do Relay.
	maxFrame = 1 << 20
	// bytesPerSecond é o que cada conexão leva em cada sentido, e burst, o que passa de uma vez.
	bytesPerSecond = 16 << 20
	burst          = 4 << 20

	pingEvery   = 15 * time.Second
	pingTimeout = 30 * time.Second
)

// ErrTooMany é o acesso que já tem conexões demais.
var ErrTooMany = errors.New("este acesso já tem conexões demais; feche uma janela do editor")

// Session é uma conexão do editor, já ligada à sandbox.
type Session struct {
	s     *Service
	grant *grant
	agent *websocket.Conn
	leave func()
}

// Open confere a credencial e chega ao servidor SSH da sandbox. Quem a recebe chama Carry.
func (s *Service) Open(ctx context.Context, token string) (*Session, error) {
	s.mu.Lock()
	g, err := s.byToken(token)
	if err == nil && g.open >= maxConnections {
		err = ErrTooMany
	}
	if err != nil {
		s.mu.Unlock()
		return nil, err
	}
	g.open++
	g.lastUsed = s.now()
	s.running.Add(1) // com mu, antes de Close esperar
	s.mu.Unlock()
	leave := sync.OnceFunc(func() {
		s.mu.Lock()
		g.open--
		g.lastUsed = s.now()
		s.mu.Unlock()
		s.running.Done()
	})
	if _, err := s.check(ctx, g); err != nil {
		leave()
		return nil, err
	}
	agent, err := s.dial.Editor(ctx, g.sandbox)
	if err != nil {
		leave()
		return nil, err
	}
	agent.SetReadLimit(maxFrame)
	return &Session{s: s, grant: g, agent: agent, leave: leave}, nil
}

// Drop desfaz uma conexão que não chegou a Carry.
func (c *Session) Drop() {
	_ = c.agent.CloseNow()
	c.leave()
}

// Carry leva os bytes entre o programa e a sandbox até um dos dois sair ou o acesso acabar.
func (c *Session) Carry(ctx context.Context, client *websocket.Conn) {
	defer c.Drop()
	client.SetReadLimit(maxFrame)
	ctx, cancel := context.WithCancel(ctx)
	var parts sync.WaitGroup
	defer parts.Wait()
	defer cancel()
	ended := make(chan struct{}, 3)
	part := func(run func()) {
		parts.Go(func() { run(); ended <- struct{}{} })
	}
	part(func() { c.copy(ctx, c.agent, client) })
	part(func() { c.copy(ctx, client, c.agent) })
	part(func() { c.ping(ctx, client) })

	code, why := websocket.StatusNormalClosure, ""
	select {
	case <-ended:
	case <-c.grant.over:
		code, why = websocket.StatusPolicyViolation, "o acesso acabou: "+c.grant.why
	}
	// A sandbox sai antes: nada mais passa enquanto o outro lado se despede.
	_ = c.agent.CloseNow()
	_ = client.Close(code, why)
}

// copy leva os quadros de src a dst, no ritmo permitido.
func (c *Session) copy(ctx context.Context, dst, src *websocket.Conn) {
	pace := pace{rate: bytesPerSecond, burst: burst}
	for {
		typ, data, err := src.Read(ctx)
		if err != nil || typ != websocket.MessageBinary {
			return
		}
		if wait := pace.take(c.s.now(), len(data)); wait > 0 {
			select {
			case <-ctx.Done():
				return
			case <-c.s.after(wait):
			}
		}
		if dst.Write(ctx, typ, data) != nil {
			return
		}
	}
}

// ping acaba quando a máquina da pessoa some, para a conexão não segurar a sandbox ligada.
func (c *Session) ping(ctx context.Context, client *websocket.Conn) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-c.s.after(pingEvery):
		}
		wait, cancel := context.WithTimeout(ctx, c.s.patience)
		err := client.Ping(wait)
		cancel()
		if err != nil {
			return
		}
	}
}

// pace limita quantos bytes passam por segundo.
type pace struct {
	rate, burst int
	// paid é até quando o que já passou ocupa o canal.
	paid time.Time
}

// take conta n bytes e diz quanto esperar antes de levá-los.
func (p *pace) take(now time.Time, n int) time.Duration {
	if floor := now.Add(-p.cost(p.burst)); p.paid.Before(floor) {
		p.paid = floor
	}
	p.paid = p.paid.Add(p.cost(n))
	return p.paid.Sub(now)
}

func (p *pace) cost(n int) time.Duration {
	return time.Duration(n) * time.Second / time.Duration(p.rate)
}

var _ Platform = (*cp.Service)(nil)

package standby

import (
	"context"
	"errors"
	"net"
	"sync"
	"sync/atomic"
)

// ErrNotActive é a recusa de uma conexão de quem não está mais na vez.
var ErrNotActive = errors.New("esta réplica não está mais na vez")

// Dial abre uma conexão, como o DialContext do http.Transport.
type Dial = func(ctx context.Context, network, addr string) (net.Conn, error)

// Guard impede que uma réplica fora da vez fale com alguém. Um processo congelado que volta
// ainda roda por um instante antes de perceber que o prazo passou: é nesse instante que ela
// serve. O valor zero deixa tudo passar, até Hold.
type Guard struct {
	lease atomic.Pointer[Lease]

	cut atomic.Bool // muda com mu, para nenhuma conexão entrar em conns depois do corte

	mu    sync.Mutex
	conns map[*conn]struct{}
}

// Hold passa a exigir a vez.
func (g *Guard) Hold(l *Lease) { g.lease.Store(l) }

func (g *Guard) open() bool {
	l := g.lease.Load()
	return !g.cut.Load() && (l == nil || l.Valid())
}

// Cut fecha tudo e não abre mais nada. O que ainda não saiu da máquina é descartado, para
// não chegar ao destino depois da troca.
func (g *Guard) Cut() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.cut.Store(true)
	for c := range g.conns {
		if t, ok := c.Conn.(interface{ SetLinger(sec int) error }); ok {
			_ = t.SetLinger(0)
		}
		_ = c.Conn.Close()
	}
	g.conns = nil
}

func (g *Guard) wrap(c net.Conn) (net.Conn, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if !g.open() {
		_ = c.Close()
		return nil, ErrNotActive
	}
	if g.conns == nil {
		g.conns = map[*conn]struct{}{}
	}
	out := &conn{Conn: c, guard: g}
	g.conns[out] = struct{}{}
	return out, nil
}

// Dial protege as conexões que next abre.
func (g *Guard) Dial(next Dial) Dial {
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		if !g.open() {
			return nil, ErrNotActive
		}
		c, err := next(ctx, network, addr)
		if err != nil {
			return nil, err
		}
		return g.wrap(c)
	}
}

// Listener protege as conexões que chegam por next.
func (g *Guard) Listener(next net.Listener) net.Listener { return &listener{next, g} }

type listener struct {
	net.Listener
	guard *Guard
}

func (l *listener) Accept() (net.Conn, error) {
	for {
		c, err := l.Listener.Accept()
		if err != nil {
			return nil, err
		}
		if c, err := l.guard.wrap(c); err == nil {
			return c, nil
		}
	}
}

type conn struct {
	net.Conn
	guard *Guard
}

func (c *conn) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	if !c.guard.open() { // também o que chegou enquanto o processo estava parado
		return 0, ErrNotActive
	}
	return n, err
}

func (c *conn) Write(p []byte) (int, error) {
	if !c.guard.open() {
		return 0, ErrNotActive
	}
	return c.Conn.Write(p)
}

// CloseWrite avisa o fim do envio, para quem repassa uma conexão nos dois sentidos.
func (c *conn) CloseWrite() error {
	if w, ok := c.Conn.(interface{ CloseWrite() error }); ok {
		return w.CloseWrite()
	}
	return c.Close()
}

func (c *conn) Close() error {
	c.guard.mu.Lock()
	delete(c.guard.conns, c)
	c.guard.mu.Unlock()
	return c.Conn.Close()
}

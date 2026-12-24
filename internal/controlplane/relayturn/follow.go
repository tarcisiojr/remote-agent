// Package relayturn acompanha, no control plane ativo, qual Relay está na vez (ADR 0062):
// leva o tráfego a ele, corta o que ficou aberto com o anterior e guarda os acessos
// cortados, que quem assume precisa conhecer.
package relayturn

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"remote-agents/internal/controlplane/provider"
	"remote-agents/internal/standby"
	"remote-agents/internal/standby/remote"
)

const (
	// followEvery é de quanto em quanto tempo se olha a vez: soma na parada de cada troca.
	followEvery = 500 * time.Millisecond
	// routeEvery é de quanto em quanto tempo se confere o rótulo sem que nada tenha mudado.
	routeEvery = 10 * time.Second
	askTimeout = 3 * time.Second
)

// Books é o registro da vez do Relay.
type Books interface {
	Current(ctx context.Context) (turn standby.Turn, reserves int, err error)
	Cut(ctx context.Context, sandboxID string, before time.Time) error
}

// Route são os pods do Relay e a rota até eles.
type Route interface {
	Pods(ctx context.Context) ([]provider.PlatformPod, error)
	To(ctx context.Context, pod string) error
}

// Relay é o cliente do Relay.
type Relay interface {
	// Redirect corta as conexões abertas e leva as novas a addr; vazio, ao endereço de sempre.
	Redirect(addr string)
	Revoke(ctx context.Context, sandboxID string, before time.Time) error
}

// Follower acompanha a vez do Relay.
type Follower struct {
	Books Books
	Route Route
	Relay Relay
	Port  string // a porta do Relay em cada pod
	Log   *slog.Logger

	reserves atomic.Int64
	astray   atomic.Bool // o rótulo não está com quem tem a vez
	held     atomic.Bool // há um Relay na vez, que recebe os cortes com ela
}

// Clear diz por que ninguém pode tomar a vez agora: um Relay que não a conhece ainda está no
// ar, e seriam dois.
func Clear(ctx context.Context, route Route) error {
	pods, err := route.Pods(ctx)
	if err != nil {
		return errors.New("a API do cluster não disse quais pods do Relay estão no ar")
	}
	for _, pod := range pods {
		if !pod.Aware {
			return fmt.Errorf("o pod %s é de um Relay sem reserva; a troca acontece quando ele terminar", pod.Name)
		}
	}
	return nil
}

// Clearance é Clear para uma API do cluster que pode demorar: quem disputa a vez espera
// pouco, e a consulta termina por conta própria, para o pedido seguinte.
type Clearance struct {
	Route Route
	Wait  time.Duration // quanto um pedido espera; menos que o prazo de quem o fez

	mu   sync.Mutex
	last *look
}

// look é uma consulta. err só vale com done fechado.
type look struct {
	began time.Time
	done  chan struct{}
	err   error
}

const (
	lookTimeout = 8 * time.Second
	// lookFresh é por quanto tempo vale uma consulta que liberou a vez, desde que começou.
	lookFresh = 10 * time.Second
)

// Clear diz por que ninguém pode tomar a vez agora.
func (c *Clearance) Clear(ctx context.Context) error {
	c.mu.Lock()
	if c.last.over() {
		l := &look{began: time.Now(), done: make(chan struct{})}
		c.last = l
		go func() {
			defer close(l.done)
			ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), lookTimeout)
			defer cancel()
			l.err = Clear(ctx, c.Route)
		}()
	}
	l := c.last
	c.mu.Unlock()
	late := time.NewTimer(c.Wait)
	defer late.Stop()
	select {
	case <-l.done:
		return l.err
	case <-late.C:
	case <-ctx.Done():
	}
	return errors.New("a API do cluster ainda não disse quais pods do Relay estão no ar")
}

// over diz se é preciso consultar de novo.
func (l *look) over() bool {
	if l == nil {
		return true
	}
	select {
	case <-l.done:
		return l.err != nil || time.Since(l.began) >= lookFresh
	default:
		return false
	}
}

// Run acompanha a vez até ctx acabar.
func (f *Follower) Run(ctx context.Context) {
	var (
		seen    int32 = -1 // a última vez levada ao cliente do Relay
		addr    string
		routed  time.Time // zero manda conferir a rota
		failing bool
	)
	ticker := time.NewTicker(followEvery)
	defer ticker.Stop()
	for {
		err := func() error {
			ctx, cancel := context.WithTimeout(ctx, askTimeout)
			defer cancel()
			turn, reserves, err := f.Books.Current(ctx)
			if err != nil {
				return fmt.Errorf("lendo a vez do Relay: %w", err)
			}
			f.reserves.Store(int64(reserves))
			pod, ip, held := remote.ParseHolder(turn.Holder)
			next := addr
			if turn.Epoch != seen {
				if next = ""; held {
					next = net.JoinHostPort(ip.String(), f.Port)
				}
				routed = time.Time{}
			}
			f.move(turn.Epoch != seen || next != addr, next)
			seen, addr = turn.Epoch, next
			if !held {
				f.astray.Store(false)
				return nil
			}
			if time.Since(routed) < routeEvery {
				return nil
			}
			pods, err := f.Route.Pods(ctx)
			if err != nil {
				f.astray.Store(true)
				return err
			}
			if !slices.ContainsFunc(pods, func(p provider.PlatformPod) bool { return p.Name == pod }) {
				// O pod saiu e ninguém assumiu: quem tem o rótulo, se houver, é um Relay sem
				// reserva, ainda no ar numa atualização.
				f.move(addr != "", "")
				addr, routed = "", time.Now()
				f.astray.Store(false)
				return nil
			}
			err = f.Route.To(ctx, pod)
			if f.astray.Store(err != nil); err != nil {
				return err
			}
			routed = time.Now()
			return nil
		}()
		if err != nil && ctx.Err() == nil && !failing {
			f.Log.Error("o tráfego do Relay pode não ter ido para quem está na vez; tentando de novo", "erro", err)
		}
		failing = err != nil
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (f *Follower) move(changed bool, addr string) {
	if changed {
		f.Relay.Redirect(addr)
		f.held.Store(addr != "")
		f.Log.Info("Relay na vez", "endereco", addr)
	}
}

// Reserve confere se outro Relay pode assumir.
func (f *Follower) Reserve(context.Context) error {
	if f.reserves.Load() == 0 {
		return errors.New("nenhum outro Relay pode assumir agora")
	}
	return nil
}

// Routed confere se as sandboxes chegam a quem está na vez. O control plane fala direto com
// ele, e não veria a falta.
func (f *Follower) Routed(context.Context) error {
	if f.astray.Load() {
		return errors.New("o Relay na vez não recebeu o rótulo que leva as sandboxes a ele")
	}
	return nil
}

// Revoke implementa controlplane.AgentAccess. O corte fica registrado antes de ir ao Relay:
// se ele não responde, ou se a vez troca no meio, quem estiver nela o recebe com a próxima
// renovação.
func (f *Follower) Revoke(ctx context.Context, sandboxID string, before time.Time) error {
	kept := f.Books.Cut(ctx, sandboxID, before)
	if kept != nil {
		f.Log.WarnContext(ctx, "o corte de acesso não foi registrado para o próximo Relay", "sandbox", sandboxID, "erro", kept)
	}
	err := f.Relay.Revoke(ctx, sandboxID, before)
	if err != nil && kept == nil && f.held.Load() {
		f.Log.InfoContext(ctx, "o Relay recebe o corte de acesso com a próxima renovação da vez", "sandbox", sandboxID, "erro", err)
		return nil
	}
	return err
}

package egress

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"sync"
	"syscall"
	"time"

	"remote-agents/internal/netguard"
	"remote-agents/internal/protocol"
)

// AllowedCIDRsEnv é a variável com as faixas internas que a instalação declara.
const AllowedCIDRsEnv = "EGRESS_ALLOWED_CIDRS"

// ParseRanges lê as faixas da rede interna a que um curinga também pode levar.
func ParseRanges(cidrs string) (netguard.Ranges, error) {
	ranges, err := netguard.ParseRanges(cidrs)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", AllowedCIDRsEnv, err)
	}
	return ranges, nil
}

// Por que um endereço foi recusado; vai só para os registros do proxy.
const (
	whyNever   = "endereço que nunca se alcança (da própria máquina, link-local ou de metadados)"
	whyOwn     = "rede em que o proxy está"
	whyPrivate = "faixa privada por um curinga; libere o nome exato ou declare a faixa em " + AllowedCIDRsEnv
	whyOther   = "faixa que não é da internet; declare-a em " + AllowedCIDRsEnv + " se for da sua rede"
)

// addressError diz que o nome só levou a endereços recusados.
type addressError struct {
	host, why, cause string
	addr             netip.Addr
}

func (e *addressError) Error() string { return "o nome aponta para um endereço recusado" }

// errNoAnswerFromAllowed: o nome tem endereços recusados, e os outros não responderam.
var errNoAnswerFromAllowed = errors.New("os endereços permitidos do destino não responderam")

// refusal diz por que não se chega ao endereço; vazio, chega-se. own são as redes do proxy,
// e exact, se quem administra liberou o destino pelo nome inteiro: é alguém que o conhece.
// Um curinga libera nomes que ninguém conferiu, e quem controla o DNS dele os aponta para
// onde quiser.
func refusal(addr netip.Addr, own, declared netguard.Ranges, exact bool) string {
	to := netguard.Target(addr)
	switch {
	case netguard.Never(to), to.IsLoopback():
		return whyNever
	case own.Contains(to), own.Contains(addr):
		return whyOwn // o banco, o cofre, as sandboxes e, no Docker, a própria máquina
	case declared.Contains(to), netguard.Internet(to):
		return ""
	case netguard.Private(to):
		if exact {
			return ""
		}
		return whyPrivate
	}
	return whyOther
}

// ownNetworks são as redes das interfaces do proxy.
func ownNetworks() (netguard.Ranges, error) {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return nil, err
	}
	var out netguard.Ranges
	for _, a := range addrs {
		if p, err := netip.ParsePrefix(a.String()); err == nil {
			out = append(out, p.Masked())
		}
	}
	return out, nil
}

// connect abre a conexão com o destino. Cada endereço é conferido na hora de conectar, já
// depois do DNS: conferir antes deixaria o nome mudar no meio. De um nome com vários, só os
// permitidos são usados. byName diz que o que respondeu só é permitido pelo nome completo.
func (p *Proxy) connect(ctx context.Context, network, addr string, exact bool) (conn net.Conn, byName bool, err error) {
	if p.Dial != nil {
		conn, err = p.Dial(ctx, network, addr)
		return conn, false, err
	}
	own, err := p.networks()
	if err != nil {
		return nil, false, fmt.Errorf("sem saber as redes do proxy: %w", err)
	}
	var (
		mu      sync.Mutex // IPv4 e IPv6 são tentados ao mesmo tempo
		refused *addressError
		tried   bool
	)
	dialer := p.dialer
	next := dialer.Control
	dialer.Control = func(network, address string, c syscall.RawConn) error {
		to, err := netip.ParseAddrPort(address)
		if err != nil {
			return err
		}
		why := refusal(to.Addr(), own, p.Declared, exact)
		mu.Lock()
		defer mu.Unlock()
		if why != "" {
			host, _, _ := net.SplitHostPort(addr)
			e := &addressError{host: host, why: why, cause: protocol.CauseAddress, addr: to.Addr()}
			if why == whyPrivate {
				e.cause = protocol.CauseWildcard
			}
			// Com outro endereço que não se alcança, o nome completo não bastaria.
			if refused == nil || refused.cause == protocol.CauseWildcard {
				refused = e
			}
			return e
		}
		tried = true
		if next != nil {
			return next(network, address, c)
		}
		return nil
	}
	conn, err = p.dial(ctx, &dialer, network, addr)
	mu.Lock()
	defer mu.Unlock()
	switch {
	case err == nil:
		to, parseErr := netip.ParseAddrPort(conn.RemoteAddr().String())
		return conn, exact && (parseErr != nil || refusal(to.Addr(), own, p.Declared, false) != ""), nil
	case refused == nil:
		return nil, false, err
	case tried: // o erro que chega é o do primeiro endereço, que pode ser o recusado
		return nil, false, errNoAnswerFromAllowed
	}
	return nil, false, refused
}

// denyAddress recusa um destino liberado que leva para dentro. O endereço fica nos
// registros do proxy: quem está na sandbox não o recebe.
func (p *Proxy) denyAddress(w http.ResponseWriter, r *http.Request, v verdict, e *addressError) {
	v.denied, v.cause = DecisionDeniedAddress, e.cause
	wait := callerWait
	if !v.policy.narrowed { // só serve para dizer de quem foi a recusa
		wait = reportWait
	}
	p.blocked.add(v.host, p.caller(r.Context(), v.ip, wait).Sandbox, v.cause, time.Now())
	p.deny(w, r, v, "nome", e.host, "endereco", e.addr.String(), "motivo", e.why)
}

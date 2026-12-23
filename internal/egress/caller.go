package egress

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"strings"
	"sync"
	"time"

	"remote-agents/internal/protocol"
)

const (
	// callerAge é por quanto tempo vale a resposta sobre um endereço.
	callerAge = 2 * time.Second
	// callerStale é por quanto tempo vale a última resposta com o control plane fora.
	callerStale = 5 * time.Minute
	// callerWait limita uma pergunta. O control plane espera por quem acabou de subir.
	callerWait = 8 * time.Second
	// reportWait é o de uma pergunta que só serve para dizer de quem foi a recusa.
	reportWait = time.Second
	// maxCallers é quantos endereços se guardam antes de esquecer os parados.
	maxCallers = 1000
	// maxSources limita os endereços enviados numa sincronia.
	maxSources = 200
)

// Resultados de uma pergunta ao control plane, para as métricas: os quatro de
// protocol.Caller*, e os dois da falha.
const (
	LookupError = "error" // sem resposta, e nenhuma guardada serve
	LookupStale = "stale" // sem resposta: vale a última
)

// Lookups são todos os resultados.
var Lookups = []string{protocol.CallerSandbox, protocol.CallerBuild, protocol.CallerUnknown, protocol.CallerAmbiguous, LookupError, LookupStale}

var errNoAnswer = errors.New("egress: o control plane não disse de quem é a conexão")

// callers guarda de quem é cada endereço. O endereço é o da conexão TCP: nenhum
// cabeçalho conta, porque a sandbox os escreve.
type callers struct {
	ask    func(ctx context.Context, ip string) (protocol.EgressCaller, error)
	looked func(result string)

	mu   sync.Mutex
	byIP map[string]*callerEntry
}

type callerEntry struct {
	turn chan struct{} // uma pergunta por vez para cada endereço
	// Só quem está em turn mexe nestes.
	tried    time.Time
	answered time.Time
	answer   protocol.EgressCaller
	err      error
	used     time.Time // de callers.mu
}

func (c *callers) entry(ip string) *callerEntry {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := time.Now()
	e := c.byIP[ip]
	if e == nil {
		if len(c.byIP) >= maxCallers {
			for k, old := range c.byIP {
				if now.Sub(old.used) > callerStale {
					delete(c.byIP, k)
				}
			}
		}
		if c.byIP == nil {
			c.byIP = map[string]*callerEntry{}
		}
		e = &callerEntry{turn: make(chan struct{}, 1)}
		c.byIP[ip] = e
	}
	e.used = now
	return e
}

// find diz de quem é o endereço, com uma resposta de no máximo age, e espera até wait por
// uma nova. Sem o control plane,
// vale a última, até callerStale; depois disso, ou sem nenhuma, é um erro.
func (c *callers) find(ctx context.Context, ip string, age, wait time.Duration) (protocol.EgressCaller, error) {
	e := c.entry(ip)
	select {
	case e.turn <- struct{}{}:
	case <-ctx.Done():
		return protocol.EgressCaller{}, ctx.Err()
	}
	defer func() { <-e.turn }()
	fresh := !e.tried.IsZero() && time.Since(e.tried) < age
	if !fresh {
		// Quem pediu pode desistir; a resposta serve às próximas conexões.
		asking, cancel := context.WithTimeout(context.WithoutCancel(ctx), wait)
		var answer protocol.EgressCaller
		answer, e.err = c.ask(asking, ip)
		cancel()
		e.tried = time.Now()
		if e.err == nil {
			e.answer, e.answered = answer, e.tried
		}
	}
	result := e.answer.Kind
	switch {
	case e.err == nil:
	case !e.answered.IsZero() && time.Since(e.answered) < callerStale:
		result = LookupStale
	default:
		result = LookupError
	}
	if !fresh && c.looked != nil {
		c.looked(result)
	}
	if result == LookupError {
		return protocol.EgressCaller{}, errors.Join(errNoAnswer, e.err)
	}
	return e.answer, nil
}

// sourceIP é o endereço de quem se conectou, na forma em que o control plane o conhece.
func sourceIP(remote string) string {
	host, _, err := net.SplitHostPort(remote)
	if err != nil {
		host = remote
	}
	ip, err := netip.ParseAddr(host)
	if err != nil {
		return ""
	}
	return ip.WithZone("").Unmap().String()
}

// owned diz se o endereço é de alguém que a plataforma reconhece.
func owned(c protocol.EgressCaller) bool {
	return c.Kind == protocol.CallerSandbox || c.Kind == protocol.CallerBuild
}

func parseHosts(hosts []string) Allowlist { return ParseAllowlist(strings.Join(hosts, ",")) }

// causeOf é a primeira lista que não tem o destino.
func causeOf(c protocol.EgressCaller, host string) string {
	for _, layer := range c.Layers {
		if !parseHosts(layer.Allow).Allowed(host) {
			return layer.Cause
		}
	}
	return protocol.CauseOrganization
}

// sourceLog junta os endereços que se conectaram desde a última sincronia.
type sourceLog struct {
	mu  sync.Mutex
	ips map[string]bool
}

func (s *sourceLog) add(ips ...string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, ip := range ips {
		if ip == "" || len(s.ips) >= maxSources {
			continue
		}
		if s.ips == nil {
			s.ips = map[string]bool{}
		}
		s.ips[ip] = true
	}
}

func (s *sourceLog) take() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]string, 0, len(s.ips))
	for ip := range s.ips {
		out = append(out, ip)
	}
	s.ips = nil
	return out
}

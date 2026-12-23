package egress

import (
	"context"
	"sync"

	"remote-agents/internal/protocol"
)

// Motivos de cortar uma conexão aberta.
const (
	// CutList: o destino saiu da lista de quem o usava, ou o nome completo que o abria.
	CutList = "list"
	// CutCaller: o endereço passou a ser de outra sandbox, ou de ninguém.
	CutCaller = "caller"
)

// Cuts são todos os motivos.
var Cuts = []string{CutList, CutCaller}

// flow é uma conexão ou um download em andamento. Sem ele, uma conexão longa continuaria
// num destino que já foi fechado.
type flow struct {
	ip, host string

	mu    sync.Mutex
	owner string // de quem era ao abrir; vazio, ainda não se sabe
	// byName diz que o destino está na rede interna e só abriu porque quem administra liberou
	// o nome completo: sem ele, um curinga que cubra o nome não segura a conexão.
	byName bool
	cut    bool
	stop   func()
}

func (f *flow) needsName() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.byName
}

// onCut diz como interromper. Se já era para interromper, interrompe agora.
func (f *flow) onCut(stop func()) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.stop = stop
	if f.cut {
		stop()
	}
}

func (f *flow) wasCut() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.cut
}

func (f *flow) interrupt() {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.cut {
		return
	}
	f.cut = true
	if f.stop != nil {
		f.stop()
	}
}

// belongsTo diz se a conexão ainda é do mesmo dono. A que abriu sem se saber de quem era
// passa a ser do primeiro que se reconhece.
func (f *flow) belongsTo(c protocol.EgressCaller) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.owner == "" {
		f.owner = ownerOf(c)
	}
	return f.owner == ownerOf(c)
}

// ownerOf identifica o dono de um endereço; vazio, ninguém que se reconheça.
func ownerOf(c protocol.EgressCaller) string {
	if !owned(c) {
		return ""
	}
	return c.Kind + " " + c.Sandbox
}

type flowSet struct {
	mu   sync.Mutex
	open map[*flow]bool
}

func (s *flowSet) add(f *flow) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.open == nil {
		s.open = map[*flow]bool{}
	}
	s.open[f] = true
}

func (s *flowSet) remove(f *flow) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.open, f)
}

func (s *flowSet) bySource() map[string][]*flow {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := map[string][]*flow{}
	for f := range s.open {
		out[f.ip] = append(out[f.ip], f)
	}
	return out
}

// start registra a conexão que v deixou passar. A política pode ter mudado entre a decisão
// e o registro: nesse caso, ela é conferida de novo aqui.
func (p *Proxy) start(ctx context.Context, v verdict) (f *flow, done func()) {
	f = &flow{ip: v.ip, host: v.host, owner: v.owner}
	p.flows.add(f)
	if p.policy.Load() != v.policy {
		p.reviewSource(ctx, v.ip, []*flow{f})
	}
	return f, func() { p.flows.remove(f) }
}

// reached registra que a conexão só abriu pelo nome completo. A política pode ter mudado
// durante a abertura, quando ainda não se sabia disso.
func (p *Proxy) reached(ctx context.Context, f *flow, v verdict) {
	f.mu.Lock()
	f.byName = true
	f.mu.Unlock()
	if p.policy.Load() != v.policy {
		p.reviewSource(ctx, v.ip, []*flow{f})
	}
}

// maxReviews é quantos endereços se conferem ao mesmo tempo.
const maxReviews = 16

// review corta as conexões que perderam o destino ou o dono. Roda a cada sincronia.
func (p *Proxy) review(ctx context.Context) {
	slots := make(chan struct{}, maxReviews)
	var all sync.WaitGroup
	for ip, flows := range p.flows.bySource() {
		slots <- struct{}{}
		all.Go(func() {
			defer func() { <-slots }()
			p.reviewSource(ctx, ip, flows)
		})
	}
	all.Wait()
}

func (p *Proxy) reviewSource(ctx context.Context, ip string, flows []*flow) {
	policy := p.policy.Load()
	allow, caller := policy.allow, protocol.EgressCaller{}
	if policy.narrowed {
		var err error
		if caller, err = p.callers.Load().find(ctx, ip, 0, callerWait); err != nil {
			return // sem resposta não se sabe de nada; as conexões novas já são recusadas
		}
		allow = parseHosts(caller.Allow)
	}
	for _, f := range flows {
		reason := ""
		switch {
		case policy.narrowed && (!owned(caller) || !f.belongsTo(caller)):
			reason = CutCaller
		case !allow.Allowed(f.host), f.needsName() && !policy.names(caller, f.host):
			reason = CutList
		default:
			continue
		}
		if !f.wasCut() {
			f.interrupt()
			p.Log.Warn("egress: conexão cortada", "destino", f.host, "origem", ip, "motivo", reason)
			if p.Cut != nil {
				p.Cut(reason)
			}
		}
	}
}

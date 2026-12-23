package network

import (
	"context"
	"errors"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/provider"
	"remote-agents/internal/protocol"
)

const (
	// listingAge é por quanto tempo uma listagem do provedor serve a todos.
	listingAge = time.Second
	// newcomerWait é quanto se espera por quem acabou de subir: o provedor pode
	// demorar a dizer o endereço dele.
	newcomerWait = 3 * time.Second
	listingLimit = 5 * time.Second
)

// directory diz de quem é cada endereço da rede das sandboxes, sem listar a cada pergunta.
type directory struct {
	list func(ctx context.Context) ([]provider.Endpoint, error)
	turn chan struct{} // quem está nela lista; os outros esperam o resultado
	at   time.Time     // quando a listagem começou
	byIP map[string][]provider.Endpoint
}

func newDirectory(list func(ctx context.Context) ([]provider.Endpoint, error)) *directory {
	return &directory{list: list, turn: make(chan struct{}, 1)}
}

// refresh devolve uma listagem com até listingAge, e quando ela começou.
func (d *directory) refresh(ctx context.Context) (map[string][]provider.Endpoint, time.Time, error) {
	select {
	case d.turn <- struct{}{}:
	case <-ctx.Done():
		return nil, time.Time{}, ctx.Err()
	}
	defer func() { <-d.turn }()
	if d.byIP != nil && time.Since(d.at) < listingAge {
		return d.byIP, d.at, nil
	}
	started := time.Now()
	// Quem pediu pode desistir; os outros esperam por esta listagem.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), listingLimit)
	defer cancel()
	list, err := d.list(ctx)
	if err != nil {
		return nil, time.Time{}, err
	}
	byIP := make(map[string][]provider.Endpoint, len(list))
	for _, e := range list {
		for _, ip := range e.IPs {
			byIP[ip] = append(byIP[ip], e)
		}
	}
	d.at, d.byIP = started, byIP
	return byIP, started, nil
}

// owner diz quem está no endereço. Antes de dizer que não é de ninguém, lista de novo:
// a sandbox pode ter subido depois da última listagem.
func (d *directory) owner(ctx context.Context, ip string) (kind, sandbox string, err error) {
	asked := time.Now()
	for {
		byIP, at, err := d.refresh(ctx)
		if err != nil {
			return "", "", err
		}
		kind, sandbox = classify(byIP[ip])
		known := kind == protocol.CallerSandbox || kind == protocol.CallerBuild
		if known || at.After(asked.Add(newcomerWait-listingAge)) {
			return kind, sandbox, nil
		}
		select {
		case <-time.After(time.Until(at.Add(listingAge))):
		case <-ctx.Done():
			return "", "", ctx.Err()
		}
	}
}

// classify resolve quem está no endereço. Quem está saindo só conta se não há outro.
func classify(at []provider.Endpoint) (kind, sandbox string) {
	var alive []provider.Endpoint
	for _, e := range at {
		if !e.Stopping {
			alive = append(alive, e)
		}
	}
	if len(alive) == 0 {
		alive = at
	}
	switch {
	case len(alive) > 1:
		return protocol.CallerAmbiguous, ""
	case len(alive) == 1 && alive[0].Sandbox != "":
		return protocol.CallerSandbox, alive[0].Sandbox
	case len(alive) == 1 && alive[0].Build:
		return protocol.CallerBuild, ""
	}
	return protocol.CallerUnknown, ""
}

// Caller diz ao proxy de quem é o endereço e a que destinos ele chega.
func (s *Service) Caller(ctx context.Context, ip string) (protocol.EgressCaller, error) {
	if s.directory == nil {
		return protocol.EgressCaller{}, errNoDirectory
	}
	kind, id, err := s.directory.owner(ctx, ip)
	if err != nil {
		return protocol.EgressCaller{}, err
	}
	out := protocol.EgressCaller{Kind: kind, Sandbox: id, Allow: []string{}}
	if kind != protocol.CallerSandbox && kind != protocol.CallerBuild {
		return out, nil
	}
	org, err := s.organization(ctx)
	if err != nil {
		return protocol.EgressCaller{}, err
	}
	if kind == protocol.CallerBuild {
		out.Allow = org.all()
		return out, nil
	}
	sb, err := s.store.GetSandbox(ctx, id)
	if errors.Is(err, cp.ErrNotFound) { // apagada: o container ainda está saindo
		return protocol.EgressCaller{Kind: protocol.CallerUnknown, Allow: []string{}}, nil
	}
	if err != nil {
		return protocol.EgressCaller{}, err
	}
	r, err := s.reachOf(ctx, org, sb.Blueprint, sb.NetworkLimit)
	if err != nil {
		return protocol.EgressCaller{}, err
	}
	out.Allow, out.Granted, out.Layers = r.hosts(), r.granted(), r.layers()
	return out, nil
}

// platform assina na auditoria o que a plataforma faz sozinha.
var platform = cp.User{ID: "platform", Name: "Plataforma", Role: cp.RoleAdmin}

var errNoDirectory = errors.New("network: este ambiente não diz de quem é cada endereço")

// missesToFail é em quantas sincronias seguidas ninguém pode ser reconhecido antes de
// dizer que a identificação falha: numa só, o tráfego pode ser de uma construção que
// acabou antes da listagem.
const missesToFail = 2

// identityRefresh é de quanto em quanto tempo se grava de novo o que não mudou.
const identityRefresh = 5 * time.Minute

// checkIdentity compara os endereços que o proxy viu com quem está de pé. É assim que se
// sabe se há NAT no caminho, antes de alguma lista depender disso.
func (s *Service) checkIdentity(ctx context.Context, sources []string) {
	if len(sources) == 0 || s.directory == nil {
		return
	}
	byIP, _, err := s.directory.refresh(ctx)
	if err != nil {
		s.log.WarnContext(ctx, "não foi possível conferir de quem é o tráfego", "erro", err)
		return
	}
	state := cp.IdentityFailing
	for _, ip := range sources {
		if kind, _ := classify(byIP[ip]); kind == protocol.CallerSandbox || kind == protocol.CallerBuild {
			state = cp.IdentityOK
		}
	}
	s.mu.Lock()
	s.misses++
	if state == cp.IdentityOK {
		s.misses = 0
	}
	wait := state == cp.IdentityFailing && s.misses < missesToFail
	s.mu.Unlock()
	if wait {
		return
	}
	before, err := s.store.NetworkIdentity(ctx)
	now := s.now().UTC()
	if err == nil && before.State == state && now.Sub(before.CheckedAt) < identityRefresh {
		return
	}
	if err == nil {
		err = s.store.SetNetworkIdentity(ctx, cp.NetworkIdentity{State: state, CheckedAt: now})
	}
	if err != nil {
		s.log.WarnContext(ctx, "não foi possível guardar o estado da identificação", "erro", err)
		return
	}
	if before.State != state {
		s.audit.Audit(ctx, platform, "network.identity", "", "de "+before.State+" para "+state)
	}
}

// Identity é o que se sabe do reconhecimento das sandboxes pela rede.
func (s *Service) Identity(ctx context.Context) (cp.NetworkIdentity, error) {
	if s.directory == nil {
		return cp.NetworkIdentity{State: cp.IdentityFailing}, nil
	}
	return s.store.NetworkIdentity(ctx)
}

// requireIdentity recusa a primeira restrição enquanto não se sabe se o proxy reconhece
// as sandboxes: como sem dono tudo é recusado, ela derrubaria a rede de todos. Sem
// nenhuma ligada não há o que derrubar, nem tráfego para conferir.
func (s *Service) requireIdentity(ctx context.Context) error {
	narrowed, err := s.store.NetworkNarrowed(ctx, s.now())
	if err != nil || narrowed {
		return err
	}
	identity, err := s.Identity(ctx)
	if err != nil || identity.State == cp.IdentityOK {
		return err
	}
	if identity.State == cp.IdentityUnknown {
		list, err := s.store.ListSandboxes(ctx, cp.Everything)
		if err != nil {
			return err
		}
		on := false
		for _, sb := range list {
			on = on || sb.State.On()
		}
		if !on {
			return nil
		}
		return ErrNotChecked
	}
	return ErrNotIdentified
}

// Package network decide para quais destinos da internet as sandboxes podem
// ir. Os destinos da instalação chegam do proxy de saída; o administrador
// libera outros, ou desliga algum deles, em Configurações > Rede.
package network

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/egress"
)

const (
	// blockRetention é por quanto tempo um bloqueio fica na tela.
	blockRetention = 7 * 24 * time.Hour
	// maxBlocks limita os bloqueios guardados.
	maxBlocks = 200
)

// Origens de um destino.
const (
	SourceInstallation = "installation"
	SourceAdmin        = "admin"
	// SourceAgent é um destino de que um agente homologado precisa.
	SourceAgent = "agent"
)

// Host é um destino como a tela mostra.
type Host struct {
	Host    string `json:"host"`
	Allowed bool   `json:"allowed"`
	// Source diz se o destino vem da instalação, de um agente homologado ou do
	// administrador.
	Source string `json:"source"`
	// AcceptsUploads avisa que o destino recebe arquivos de qualquer pessoa.
	AcceptsUploads bool      `json:"acceptsUploads"`
	CreatedBy      string    `json:"createdBy,omitempty"`
	CreatedAt      time.Time `json:"createdAt,omitzero"`
}

// Service guarda as regras e responde ao proxy de saída.
type Service struct {
	// Agents devolve os destinos dos agentes homologados; nil não soma nada.
	Agents func(ctx context.Context) ([]string, error)

	store cp.NetworkStore
	audit cp.Auditor
	log   *slog.Logger
	now   func() time.Time

	mu   sync.RWMutex
	base []string // destinos da instalação, informados pelo proxy
	// started conta as sincronizações do proxy; applied é a mais recente que
	// terminou, e wake avisa quem espera por uma.
	started, applied uint64
	wake             chan struct{}
}

// New cria o serviço.
func New(store cp.NetworkStore, audit cp.Auditor, log *slog.Logger) *Service {
	return &Service{store: store, audit: audit, log: log, now: time.Now, wake: make(chan struct{})}
}

func (s *Service) installation() []string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.base
}

// builtin são os destinos que valem sem regra do administrador, com a origem
// de cada um: os da instalação e os dos agentes homologados.
func (s *Service) builtin(ctx context.Context) ([]string, map[string]string, error) {
	hosts := slices.Clone(s.installation())
	source := map[string]string{}
	for _, h := range hosts {
		source[h] = SourceInstallation
	}
	if s.Agents == nil {
		return hosts, source, nil
	}
	agents, err := s.Agents(ctx)
	if err != nil {
		return nil, nil, err
	}
	for _, h := range agents {
		if _, ok := source[h]; !ok {
			hosts, source[h] = append(hosts, h), SourceAgent
		}
	}
	return hosts, source, nil
}

// Hosts devolve os destinos da instalação e os do administrador, em ordem.
func (s *Service) Hosts(ctx context.Context) ([]Host, error) {
	rules, err := s.store.ListNetworkRules(ctx)
	if err != nil {
		return nil, err
	}
	base, source, err := s.builtin(ctx)
	if err != nil {
		return nil, err
	}
	byHost := map[string]Host{}
	for _, h := range base {
		byHost[h] = Host{Host: h, Allowed: true, Source: source[h]}
	}
	for _, r := range rules {
		h, fromBase := byHost[r.Host]
		if !fromBase {
			h = Host{Host: r.Host, Source: SourceAdmin}
		}
		h.Allowed, h.CreatedBy, h.CreatedAt = r.Allowed, r.CreatedBy, r.CreatedAt
		if fromBase || r.Allowed { // desligar um destino que não é da instalação não deixa rastro
			byHost[r.Host] = h
		}
	}
	out := make([]Host, 0, len(byHost))
	for _, h := range byHost {
		h.AcceptsUploads = AcceptsUploads(h.Host)
		out = append(out, h)
	}
	slices.SortFunc(out, func(a, b Host) int {
		return strings.Compare(strings.TrimPrefix(a.Host, "."), strings.TrimPrefix(b.Host, "."))
	})
	return out, nil
}

// Allow libera o destino, ou religa um da instalação.
func (s *Service) Allow(ctx context.Context, user cp.User, raw string) (Host, error) {
	if err := cp.Authorize(user, cp.ManageNetwork, cp.OrgWide); err != nil {
		return Host{}, err
	}
	host, err := NormalizeHost(raw)
	if err != nil {
		return Host{}, err
	}
	_, source, err := s.builtin(ctx)
	if err != nil {
		return Host{}, err
	}
	if from, ok := source[host]; ok {
		if err := s.store.DeleteNetworkRule(ctx, host); err != nil && !errors.Is(err, cp.ErrNotFound) {
			return Host{}, err
		}
		s.audit.Audit(ctx, user, "network.allow", host, "destino da instalação religado")
		return Host{Host: host, Allowed: true, Source: from, AcceptsUploads: AcceptsUploads(host)}, nil
	}
	rule := cp.NetworkRule{Host: host, Allowed: true, CreatedBy: user.Name, CreatedAt: s.now().UTC()}
	if err := s.store.PutNetworkRule(ctx, rule); err != nil {
		return Host{}, err
	}
	s.audit.Audit(ctx, user, "network.allow", host, "")
	return Host{Host: host, Allowed: true, Source: SourceAdmin, AcceptsUploads: AcceptsUploads(host), CreatedBy: rule.CreatedBy, CreatedAt: rule.CreatedAt}, nil
}

// Remove tira o destino do administrador ou desliga um da instalação.
func (s *Service) Remove(ctx context.Context, user cp.User, host string) error {
	if err := cp.Authorize(user, cp.ManageNetwork, cp.OrgWide); err != nil {
		return err
	}
	_, source, err := s.builtin(ctx)
	if err != nil {
		return err
	}
	if _, ok := source[host]; ok {
		rule := cp.NetworkRule{Host: host, Allowed: false, CreatedBy: user.Name, CreatedAt: s.now().UTC()}
		if err := s.store.PutNetworkRule(ctx, rule); err != nil {
			return err
		}
		s.audit.Audit(ctx, user, "network.block", host, "destino da instalação desligado")
		return nil
	}
	if err := s.store.DeleteNetworkRule(ctx, host); err != nil {
		return err
	}
	s.audit.Audit(ctx, user, "network.remove", host, "")
	return nil
}

// Blocks devolve os domínios recusados que continuam fora da allowlist.
func (s *Service) Blocks(ctx context.Context) ([]cp.NetworkBlock, error) {
	allow, err := s.allowlist(ctx)
	if err != nil {
		return nil, err
	}
	blocks, err := s.store.ListNetworkBlocks(ctx)
	if err != nil {
		return nil, err
	}
	policy := egress.ParseAllowlist(strings.Join(allow, ","))
	return slices.DeleteFunc(blocks, func(b cp.NetworkBlock) bool { return policy.Allowed(b.Host) }), nil
}

// Sync recebe do proxy os destinos da instalação e os bloqueios desde a última
// vez, e devolve a allowlist que ele deve aplicar.
func (s *Service) Sync(ctx context.Context, base []string, blocked []cp.NetworkBlock) ([]string, error) {
	s.mu.Lock()
	s.started++
	turn := s.started
	s.mu.Unlock()
	s.setInstallation(base)
	if len(blocked) > maxBlocks {
		blocked = blocked[:maxBlocks]
	}
	if len(blocked) > 0 {
		if err := s.store.RecordNetworkBlocks(ctx, blocked, s.now().Add(-blockRetention), maxBlocks); err != nil {
			// Os bloqueios são só informativos: a política segue valendo.
			s.log.WarnContext(ctx, "falha ao guardar os bloqueios do proxy", "erro", err)
		}
	}
	allow, err := s.allowlist(ctx)
	if err == nil {
		s.syncDone(turn)
	}
	return allow, err
}

// syncDone anota que o proxy recebeu a allowlist lida na sincronização turn.
func (s *Service) syncDone(turn uint64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.applied = max(s.applied, turn)
	close(s.wake)
	s.wake = make(chan struct{})
}

// WaitSync espera o proxy buscar a allowlist numa sincronização que comece
// depois desta chamada: só então o que acabou de mudar (um destino liberado,
// os de uma instalação) vale nele.
func (s *Service) WaitSync(ctx context.Context) error {
	s.mu.RLock()
	after := s.started
	s.mu.RUnlock()
	for {
		s.mu.RLock()
		applied, wake := s.applied, s.wake
		s.mu.RUnlock()
		if applied > after {
			return nil
		}
		select {
		case <-wake:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

func (s *Service) setInstallation(base []string) {
	clean := make([]string, 0, len(base))
	for _, h := range base {
		if h = strings.ToLower(strings.TrimSpace(h)); h != "" && !slices.Contains(clean, h) {
			clean = append(clean, h)
		}
	}
	s.mu.Lock()
	s.base = clean
	s.mu.Unlock()
}

// allowlist é a instalação e os agentes homologados, sem os desligados, mais o
// que o administrador liberou.
func (s *Service) allowlist(ctx context.Context) ([]string, error) {
	rules, err := s.store.ListNetworkRules(ctx)
	if err != nil {
		return nil, err
	}
	off := map[string]bool{}
	var extra []string
	for _, r := range rules {
		if r.Allowed {
			extra = append(extra, r.Host)
		} else {
			off[r.Host] = true
		}
	}
	base, _, err := s.builtin(ctx)
	if err != nil {
		return nil, err
	}
	out := []string{}
	for _, h := range base {
		if !off[h] {
			out = append(out, h)
		}
	}
	for _, h := range extra {
		if !slices.Contains(out, h) {
			out = append(out, h)
		}
	}
	return out, nil
}

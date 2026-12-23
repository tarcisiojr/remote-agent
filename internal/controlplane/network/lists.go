package network

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"

	cp "remote-agents/internal/controlplane"
)

// Refusal é uma recusa que a tela precisa distinguir das outras.
type Refusal struct{ Code, Message string }

func (r *Refusal) Error() string { return r.Message }

func (r *Refusal) Unwrap() error { return cp.ErrConflict }

// Recusas ao mudar uma lista.
var (
	// ErrListChanged: a revisão enviada não é mais a que está guardada.
	ErrListChanged = &Refusal{"network_list_changed", "Outra pessoa mudou esta lista. Carregue a atual antes de salvar."}
	// ErrNotIdentified: restringir agora derrubaria a rede de todos.
	ErrNotIdentified = &Refusal{"network_not_identified", "A plataforma ainda não reconhece de qual sandbox vem o tráfego. Quem administra vê o motivo em Configurações → Rede."}
	// ErrNotChecked: nenhuma sandbox acessou a internet ainda, e é pelo tráfego que se confere.
	ErrNotChecked = &Refusal{"network_not_identified", "A plataforma ainda não conferiu se reconhece as sandboxes pela rede. Ela confere quando uma delas acessa a internet: tente de novo em alguns segundos."}
)

// Situação de um destino da lista.
const (
	// StatusActive: as sandboxes o alcançam.
	StatusActive = "active"
	// StatusTeam: só as sandboxes de um time o alcançam.
	StatusTeam = "team"
	// StatusOutside: a organização não o libera. Fica guardado, sem efeito.
	StatusOutside = "outside"
	// StatusPending: fora da organização, com um pedido à espera.
	StatusPending = "pending"
)

// ListedHost é um destino da lista de um blueprint.
type ListedHost struct {
	Host           string `json:"host"`
	Status         string `json:"status"`
	AcceptsUploads bool   `json:"acceptsUploads,omitempty"`
	// Granted diz que ele só vale neste blueprint; ExpiresAt falta se é sem prazo.
	Granted   bool      `json:"granted,omitempty"`
	ExpiresAt time.Time `json:"expiresAt,omitzero"`
	// Teams são os times que o têm, dos que a pessoa vê; só com StatusTeam.
	Teams []string `json:"teams,omitempty"`
}

// GrantedHost é um destino de fora da organização, liberado ao blueprint.
type GrantedHost struct {
	Host      string    `json:"host"`
	ExpiresAt time.Time `json:"expiresAt,omitzero"`
}

// SharedHost é um destino liberado a um time que a pessoa vê.
type SharedHost struct {
	Host string `json:"host"`
	Team string `json:"team"`
}

// BlueprintNetwork é a rede de um blueprint como a tela mostra.
type BlueprintNetwork struct {
	// Restricted diz que o blueprint tem lista própria. Sem ela, vale a da organização, e
	// Hosts vem vazio; com ela e sem nenhum destino, as sandboxes só falam com o agente.
	Restricted bool         `json:"restricted"`
	Hosts      []ListedHost `json:"hosts"`
	// Revision é 0 sem lista.
	Revision  int       `json:"revision"`
	UpdatedAt time.Time `json:"updatedAt,omitzero"`
	// Warnings é o que pode deixar de funcionar com esta lista.
	Warnings []string `json:"warnings"`
	Editable bool     `json:"editable"`
	// Granted são os destinos liberados só a este blueprint, estejam ou não na lista.
	Granted []GrantedHost `json:"granted"`
	// UpdatedBy e Available, os destinos que a lista pode ter, só vão a quem a edita.
	UpdatedBy string   `json:"updatedBy,omitempty"`
	Available []string `json:"available,omitempty"`
	// TeamHosts são os que só as sandboxes de um time alcançam, também só para quem edita.
	TeamHosts []SharedHost `json:"teamHosts,omitempty"`
}

// ListRequest troca a lista de um blueprint. Revision é a da lista que a pessoa viu; 0,
// ela não viu nenhuma.
type ListRequest struct {
	Hosts    []string `json:"hosts"`
	Revision int      `json:"revision"`
}

// blueprint devolve o que a pessoa vê; o resto não existe para ela.
func (s *Service) blueprint(ctx context.Context, user cp.User, id string) (cp.Blueprint, error) {
	b, err := s.Blueprints(ctx, user, id)
	if errors.Is(err, cp.ErrInvalidInput) {
		err = cp.ErrNotFound
	}
	return b, err
}

// List devolve a rede do blueprint.
func (s *Service) List(ctx context.Context, user cp.User, id string) (BlueprintNetwork, error) {
	b, err := s.blueprint(ctx, user, id)
	if err != nil {
		return BlueprintNetwork{}, err
	}
	list, err := s.store.NetworkList(ctx, id)
	if err != nil {
		return BlueprintNetwork{}, err
	}
	r, all, err := s.widest(ctx, id)
	if err != nil {
		return BlueprintNetwork{}, err
	}
	return s.view(ctx, r, all, user, b, list)
}

// view monta a rede do blueprint para a pessoa; all são as liberações de todos.
func (s *Service) view(ctx context.Context, r reach, all []cp.NetworkGrant, user cp.User, b cp.Blueprint, list *cp.NetworkList) (BlueprintNetwork, error) {
	out := BlueprintNetwork{Hosts: []ListedHost{}, Warnings: []string{}, Granted: []GrantedHost{}, Editable: cp.Can(user, cp.EditBlueprintNetwork, b.Resource())}
	for _, g := range r.grants {
		out.Granted = append(out.Granted, GrantedHost{g.Host, g.ExpiresAt})
	}
	teams, err := s.visibleTeams(ctx, user, all)
	if err != nil {
		return BlueprintNetwork{}, err
	}
	shared := slices.DeleteFunc(slices.Clone(all), func(g cp.NetworkGrant) bool { return teams[g.TeamID] == "" })
	ceiling := cp.JoinHosts(r.ceiling())
	if out.Editable {
		out.Available = ceiling
		for _, g := range shared {
			if !cp.HostWithin(ceiling, g.Host) {
				out.TeamHosts = append(out.TeamHosts, SharedHost{g.Host, teams[g.TeamID]})
			}
		}
	}
	if list == nil {
		return out, nil
	}
	waiting, err := s.waiting(ctx, cp.NetworkTarget{BlueprintID: b.ID})
	if err != nil {
		return BlueprintNetwork{}, err
	}
	out.Restricted, out.Revision, out.UpdatedAt = true, list.Revision, list.UpdatedAt
	if out.Editable {
		out.UpdatedBy = list.UpdatedBy
	}
	for _, h := range list.Hosts {
		item := ListedHost{Host: h, Status: StatusOutside, AcceptsUploads: AcceptsUploads(h)}
		grant := slices.IndexFunc(r.grants, func(g cp.NetworkGrant) bool { return overlap(h, g.Host) })
		switch {
		case overlap(h, r.org.hosts...):
			item.Status = StatusActive
		case grant >= 0:
			item.Status, item.Granted, item.ExpiresAt = StatusActive, true, r.grants[grant].ExpiresAt
		case overlap(h, hostsOf(shared)...):
			item.Status = StatusTeam
			for _, g := range shared {
				if overlap(h, g.Host) && !slices.Contains(item.Teams, teams[g.TeamID]) {
					item.Teams = append(item.Teams, teams[g.TeamID])
				}
			}
		case cp.HostWithin(waiting, h):
			item.Status = StatusPending
		}
		out.Hosts = append(out.Hosts, item)
	}
	out.Warnings = s.warnings(b, ceiling, list.Hosts)
	return out, nil
}

// overlap diz se algum nome cabe nos dois lados.
func overlap(host string, others ...string) bool {
	return len(cp.IntersectHosts([]string{host}, others)) > 0
}

const (
	goModules  = "proxy.golang.org"
	goChecksum = "sum.golang.org"
)

// registries são os servidores de imagens mais comuns: sem nenhum deles, um blueprint com
// Docker dificilmente baixa alguma.
var registries = []string{"registry-1.docker.io", "ghcr.io", "quay.io", "gcr.io", "public.ecr.aws", "mcr.microsoft.com", "registry.gitlab.com"}

// warnings diz o que a lista deixa sem funcionar. Nada disto impede salvar.
func (s *Service) warnings(b cp.Blueprint, ceiling, list []string) []string {
	out := []string{}
	reached := cp.IntersectHosts(ceiling, list)
	for _, h := range s.GitHosts {
		if cp.HostWithin(ceiling, h) && !cp.HostWithin(reached, h) {
			out = append(out, fmt.Sprintf("Sandboxes sem conta de código não vão clonar de %s.", h))
		}
	}
	modules, checksum := cp.HostWithin(reached, goModules), cp.HostWithin(reached, goChecksum)
	if modules != checksum {
		missing := goChecksum
		if checksum {
			missing = goModules
		}
		out = append(out, fmt.Sprintf("Projetos em Go precisam também de %s.", missing))
	}
	if b.Docker && !slices.ContainsFunc(registries, func(h string) bool { return cp.HostWithin(reached, h) }) {
		out = append(out, "Este blueprint tem Docker, e a lista não tem nenhum servidor de imagens: docker pull vai falhar.")
	}
	return out
}

// GitHostsOf tira os nomes dos endereços dos servidores de código.
func GitHostsOf(urls ...string) []string {
	var out []string
	for _, raw := range urls {
		if u, err := url.Parse(raw); err == nil && u.Hostname() != "" {
			out = append(out, u.Hostname())
		}
	}
	return out
}

// normalizeList confere os destinos de uma lista e tira os repetidos.
func normalizeList(raw []string) ([]string, error) {
	if raw == nil {
		return nil, fmt.Errorf("%w: informe os destinos; uma lista vazia fecha todos", cp.ErrInvalidInput)
	}
	hosts := make([]string, 0, len(raw))
	for _, item := range raw {
		h, err := cp.NormalizeHost(item)
		if err != nil {
			return nil, err
		}
		hosts = append(hosts, h)
	}
	slices.SortFunc(hosts, func(a, b string) int { return strings.Compare(strings.TrimPrefix(a, "."), strings.TrimPrefix(b, ".")) })
	hosts = slices.Compact(hosts)
	if len(hosts) > cp.MaxNetworkHosts {
		return nil, fmt.Errorf("%w: uma lista tem até %d destinos", cp.ErrInvalidInput, cp.MaxNetworkHosts)
	}
	return hosts, nil
}

// anyTeam é o teto do blueprint com o que os times têm, e sem o que só outros blueprints têm.
func anyTeam(r reach, all []cp.NetworkGrant) []string {
	return slices.Concat(r.ceiling(), hostsOf(slices.DeleteFunc(slices.Clone(all), func(g cp.NetworkGrant) bool { return g.TeamID == "" })))
}

// widest é o alcance do blueprint e as liberações de todos. A auditoria conta as dos times
// ao dizer que uma lista afrouxou: quem está num deles passa a alcançar mais.
func (s *Service) widest(ctx context.Context, id string) (reach, []cp.NetworkGrant, error) {
	r, err := s.targetReach(ctx, cp.NetworkTarget{BlueprintID: id})
	if err != nil {
		return r, nil, err
	}
	all, err := s.allGrants(ctx)
	return r, all, err
}

// SetList restringe as sandboxes do blueprint a estes destinos, inclusive as abertas. O que
// a organização não libera fica guardado, sem efeito: nada aqui amplia o alcance dela.
func (s *Service) SetList(ctx context.Context, user cp.User, id string, req ListRequest) (BlueprintNetwork, error) {
	b, err := s.blueprint(ctx, user, id)
	if err != nil {
		return BlueprintNetwork{}, err
	}
	if err := cp.Authorize(user, cp.EditBlueprintNetwork, b.Resource()); err != nil {
		return BlueprintNetwork{}, err
	}
	hosts, err := normalizeList(req.Hosts)
	if err != nil {
		return BlueprintNetwork{}, err
	}
	if err := s.requireIdentity(ctx); err != nil {
		return BlueprintNetwork{}, err
	}
	r, all, err := s.widest(ctx, id)
	if err != nil {
		return BlueprintNetwork{}, err
	}
	before, err := s.store.NetworkList(ctx, id)
	if err != nil {
		return BlueprintNetwork{}, err
	}
	saved, err := s.store.PutNetworkList(ctx, cp.NetworkList{BlueprintID: id, Catalog: b.Source == cp.BlueprintBuiltin, Hosts: hosts, Revision: req.Revision, UpdatedBy: user.Name, UpdatedAt: s.now().UTC()})
	if errors.Is(err, cp.ErrConflict) {
		return BlueprintNetwork{}, ErrListChanged
	}
	if err != nil {
		return BlueprintNetwork{}, err
	}
	s.audit.Audit(ctx, user, "blueprint.network", id, changeDetail(before, &saved, anyTeam(r, all)))
	return s.view(ctx, r, all, user, b, &saved)
}

// ClearList volta o blueprint aos destinos da organização.
func (s *Service) ClearList(ctx context.Context, user cp.User, id string, revision int) error {
	b, err := s.blueprint(ctx, user, id)
	if err != nil {
		return err
	}
	if err := cp.Authorize(user, cp.EditBlueprintNetwork, b.Resource()); err != nil {
		return err
	}
	r, all, err := s.widest(ctx, id)
	if err != nil {
		return err
	}
	before, err := s.store.NetworkList(ctx, id)
	if err != nil {
		return err
	}
	err = s.store.DeleteNetworkList(ctx, id, revision)
	if errors.Is(err, cp.ErrConflict) {
		return ErrListChanged
	}
	if err != nil {
		return err
	}
	s.audit.Audit(ctx, user, "blueprint.network", id, changeDetail(before, nil, anyTeam(r, all)))
	return nil
}

// changeDetail diz o que entrou e o que saiu, e marca a mudança que ampliou o alcance.
func changeDetail(before, after *cp.NetworkList, ceiling []string) string {
	hosts := func(l *cp.NetworkList) []string {
		if l == nil {
			return nil
		}
		return l.Hosts
	}
	old, now := hosts(before), hosts(after)
	var parts []string
	switch {
	case after == nil:
		parts = append(parts, "voltou aos destinos da organização")
	case before == nil:
		parts = append(parts, "passou a ter lista própria")
	}
	missing := func(in, from []string) string {
		return strings.Join(slices.DeleteFunc(slices.Clone(in), func(h string) bool { return slices.Contains(from, h) }), ", ")
	}
	if in := missing(now, old); in != "" {
		parts = append(parts, "entrou: "+in)
	}
	if out := missing(old, now); out != "" {
		parts = append(parts, "saiu: "+out)
	}
	if len(parts) == 0 {
		parts = append(parts, "sem mudança")
	}
	detail := strings.Join(parts, "; ")
	if !cp.HostsWithin(cp.NarrowHosts(ceiling, now), cp.NarrowHosts(ceiling, old)) {
		detail += " (afrouxou)"
	}
	return detail
}

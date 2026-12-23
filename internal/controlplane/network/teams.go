package network

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/notify"
)

// Este arquivo cuida do que é de um time: de que sandboxes ele é, quem o vê e como se diz
// a quem um destino foi liberado. O pedido e a resposta são os mesmos de um blueprint.

// belongs diz se a pessoa é do time e ainda opera agentes.
func belongs(u cp.User, teamID string) bool {
	return teamID != "" && !u.Disabled && cp.CheckShare(u, teamID) == nil
}

// teamOf é o time cujos destinos a sandbox alcança: o dela, enquanto o dono for dele e
// tiver acesso. É lido a cada pergunta, e por isso a mudança de time vale na hora.
func (s *Service) teamOf(ctx context.Context, sb cp.Sandbox) (string, error) {
	if sb.TeamID == "" {
		return "", nil
	}
	owner, err := s.store.GetUser(ctx, sb.OwnerID)
	if errors.Is(err, cp.ErrNotFound) || err == nil && !belongs(owner, sb.TeamID) {
		return "", nil
	}
	return sb.TeamID, err
}

// stillThere diz se a pessoa ainda pode saber do que foi liberado ao alvo.
func (s *Service) stillThere(ctx context.Context, of cp.NetworkTarget, userID string) bool {
	if of.TeamID == "" || userID == "" {
		return userID != ""
	}
	u, err := s.store.GetUser(ctx, userID)
	if err != nil && !errors.Is(err, cp.ErrNotFound) {
		s.log.WarnContext(ctx, "a pessoa não foi avisada sobre um destino do time", "erro", err)
	}
	return err == nil && belongs(u, of.TeamID)
}

// audience é a quem um destino é liberado, com o nome que as pessoas conhecem.
type audience struct {
	cp.NetworkTarget
	name string
}

// String é a forma da auditoria: "blueprint API".
func (a audience) String() string {
	if a.TeamID != "" {
		return "time " + a.name
	}
	return "blueprint " + a.name
}

// in é a forma dos avisos: "no blueprint API".
func (a audience) in() string {
	a.name = notify.Plain(a.name)
	return "no " + a.String()
}

// names são os nomes dos blueprints e dos times por ID.
type names struct{ blueprints, teams map[string]string }

func (n names) of(t cp.NetworkTarget) audience {
	if t.TeamID != "" {
		return audience{t, cmp.Or(n.teams[t.TeamID], t.TeamID)}
	}
	return audience{t, n.blueprint(t.BlueprintID)}
}

func (n names) blueprint(id string) string { return cmp.Or(n.blueprints[id], id) }

// exists diz se o alvo ainda existe: um blueprint pode sair do catálogo.
func (n names) exists(t cp.NetworkTarget) bool {
	return n.teams[t.TeamID] != "" || n.blueprints[t.BlueprintID] != ""
}

func (s *Service) names(ctx context.Context) (names, error) {
	out := names{map[string]string{}, map[string]string{}}
	blueprints, err := s.AllBlueprints(ctx)
	if err != nil {
		return out, err
	}
	for _, b := range blueprints {
		out.blueprints[b.ID] = b.Name
	}
	teams, err := s.store.ListTeams(ctx)
	for _, t := range teams {
		out.teams[t.ID] = t.Name
	}
	return out, err
}

// TeamHost é um destino liberado só às sandboxes de um time.
type TeamHost struct {
	Host           string    `json:"host"`
	AcceptsUploads bool      `json:"acceptsUploads,omitempty"`
	ExpiresAt      time.Time `json:"expiresAt,omitzero"`
}

// TeamNetwork são os destinos de um time.
type TeamNetwork struct {
	Hosts []TeamHost `json:"hosts"`
	// Waiting são os pedidos à espera, de qualquer pessoa do time.
	Waiting []string `json:"waiting"`
}

// Team mostra os destinos do time a quem é dele e a quem administra.
func (s *Service) Team(ctx context.Context, user cp.User, id string) (TeamNetwork, error) {
	if err := cp.Authorize(user, cp.ViewTeamNetwork, cp.Resource{TeamID: id}); err != nil {
		return TeamNetwork{}, err
	}
	if _, err := s.store.GetTeam(ctx, id); err != nil {
		return TeamNetwork{}, err
	}
	of := cp.NetworkTarget{TeamID: id}
	grants, err := s.grants(ctx, of)
	if err != nil {
		return TeamNetwork{}, err
	}
	out := TeamNetwork{Hosts: []TeamHost{}}
	for _, g := range grants {
		out.Hosts = append(out.Hosts, TeamHost{g.Host, AcceptsUploads(g.Host), g.ExpiresAt})
	}
	out.Waiting, err = s.waiting(ctx, of)
	slices.Sort(out.Waiting)
	return out, err
}

// visibleTeams são os times cujos destinos a pessoa vê, dos que têm algum em grants, com o
// nome de cada um.
func (s *Service) visibleTeams(ctx context.Context, user cp.User, grants []cp.NetworkGrant) (map[string]string, error) {
	sees := func(id string) bool { return id != "" && cp.Can(user, cp.ViewTeamNetwork, cp.Resource{TeamID: id}) }
	if !slices.ContainsFunc(grants, func(g cp.NetworkGrant) bool { return sees(g.TeamID) }) {
		return nil, nil
	}
	teams, err := s.store.ListTeams(ctx)
	out := map[string]string{}
	for _, t := range teams {
		if sees(t.ID) {
			out[t.ID] = t.Name
		}
	}
	return out, err
}

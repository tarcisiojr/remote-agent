package access

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/notify"
)

const (
	maxClaim      = 200
	maxGroup      = 256
	maxGroupLinks = 500
	// groupsNoticeEvery é de quanto em quanto tempo quem administra é avisado de que os
	// grupos de um provedor não puderam ser lidos. A auditoria registra cada vez.
	groupsNoticeEvery = 24 * time.Hour
	// followTime é quanto o login tem para mudar os times, mesmo sem ninguém esperando.
	followTime = 30 * time.Second
)

// GroupStore é o que as regras dos grupos guardam e consultam.
type GroupStore interface {
	cp.LoginGroupStore
	ListLoginProviders(ctx context.Context) ([]cp.LoginProvider, error)
	UnsureGroups(ctx context.Context, userID, provider string) error
}

// GroupPlatform é o que os grupos usam do resto da plataforma.
type GroupPlatform interface {
	cp.Auditor
	NotifyAdmins(ctx context.Context, text string)
}

// TeamFollower põe e tira a pessoa dos times que os grupos dela dão.
type TeamFollower interface {
	FollowGroups(ctx context.Context, person cp.User, provider string, want map[string]cp.TeamRole) error
}

// Groups liga os grupos de cada provedor de login aos times (ADR 0053).
type Groups struct {
	store    GroupStore
	platform GroupPlatform
	teams    TeamFollower
	now      func() time.Time
}

// NewGroups cria o serviço.
func NewGroups(store GroupStore, platform GroupPlatform, teams TeamFollower) *Groups {
	return &Groups{store: store, platform: platform, teams: teams, now: time.Now}
}

// provider devolve o nome de um provedor que pode ter grupos.
func (g *Groups) provider(ctx context.Context, id string) (string, error) {
	if id == cp.SSOProvider {
		return "SSO da instalação", nil
	}
	list, err := g.store.ListLoginProviders(ctx)
	if err != nil {
		return "", err
	}
	i := slices.IndexFunc(list, func(p cp.LoginProvider) bool { return p.ID == id })
	if i < 0 {
		return "", cp.ErrNotFound
	}
	if list[i].Kind == cp.LoginGoogle {
		return "", fmt.Errorf("%w: o Google não informa os grupos no login", cp.ErrInvalidInput)
	}
	return list[i].Name, nil
}

// Rules devolve as regras dos grupos de um provedor.
func (g *Groups) Rules(ctx context.Context, provider string) (cp.LoginGroups, error) {
	if _, err := g.provider(ctx, provider); err != nil {
		return cp.LoginGroups{}, err
	}
	return g.store.LoginGroups(ctx, provider)
}

func cleanText(text string, limit int) (string, bool) {
	text = strings.TrimSpace(text)
	return text, utf8.RuneCountInString(text) <= limit && utf8.ValidString(text) &&
		!strings.ContainsFunc(text, func(r rune) bool { return r < ' ' || cp.HiddenRune(r) })
}

func normalizeGroups(r cp.LoginGroups) (cp.LoginGroups, error) {
	var ok bool
	if r.Claim, ok = cleanText(r.Claim, maxClaim); !ok {
		return r, fmt.Errorf("%w: o nome do campo dos grupos tem até %d caracteres, sem quebra de linha", cp.ErrInvalidInput, maxClaim)
	}
	if r.AdminGroup, ok = cleanText(r.AdminGroup, maxGroup); !ok {
		return r, fmt.Errorf("%w: o nome do grupo de administradores tem até %d caracteres, sem quebra de linha", cp.ErrInvalidInput, maxGroup)
	}
	if r.Claim == "" && r.AdminGroup != "" {
		return r, fmt.Errorf("%w: para um grupo dar o papel de administrador, informe o campo dos grupos", cp.ErrInvalidInput)
	}
	if len(r.Links) > maxGroupLinks {
		return r, fmt.Errorf("%w: são até %d ligações por provedor", cp.ErrInvalidInput, maxGroupLinks)
	}
	links, seen := make([]cp.GroupLink, 0, len(r.Links)), map[[2]string]bool{}
	for _, l := range r.Links {
		if l.Group, ok = cleanText(l.Group, maxGroup); !ok || l.Group == "" || l.TeamID == "" || !cp.ValidTeamRole(l.Role) {
			return r, fmt.Errorf("%w: cada ligação tem o nome do grupo, o time e o papel (maintainer ou member)", cp.ErrInvalidInput)
		}
		key := [2]string{l.Group, l.TeamID}
		if seen[key] {
			return r, fmt.Errorf("%w: o grupo %q já está ligado a este time", cp.ErrInvalidInput, l.Group)
		}
		seen[key] = true
		links = append(links, l)
	}
	r.Links = links
	r.Sort()
	return r, nil
}

// SetRules troca as regras dos grupos de um provedor. Valem a partir do próximo login de
// cada pessoa.
func (g *Groups) SetRules(ctx context.Context, actor cp.User, r cp.LoginGroups) (cp.LoginGroups, error) {
	if err := cp.Authorize(actor, cp.ManageAccess, cp.OrgWide); err != nil {
		return cp.LoginGroups{}, err
	}
	name, err := g.provider(ctx, r.Provider)
	if err != nil {
		return cp.LoginGroups{}, err
	}
	if r, err = normalizeGroups(r); err != nil {
		return cp.LoginGroups{}, err
	}
	old, err := g.store.LoginGroups(ctx, r.Provider)
	if err != nil {
		return cp.LoginGroups{}, err
	}
	if err := g.store.PutLoginGroups(ctx, r); err != nil {
		if errors.Is(err, cp.ErrNotFound) {
			err = fmt.Errorf("%w: um dos times não existe mais", cp.ErrInvalidInput)
		}
		return cp.LoginGroups{}, err
	}
	g.platform.Audit(context.WithoutCancel(ctx), actor, "login.groups_update", r.Provider, name+": "+describeGroups(old, r))
	return g.store.LoginGroups(ctx, r.Provider)
}

// describeGroups diz, para a auditoria, o que mudou nas regras.
func describeGroups(old, now cp.LoginGroups) string {
	var parts []string
	if old.Stopped == cp.GroupsMoved {
		parts = append(parts, "conferiu as regras para o endereço novo do provedor")
	}
	for _, c := range []struct{ what, from, to string }{{"campo", old.Claim, now.Claim}, {"grupo de administradores", old.AdminGroup, now.AdminGroup}} {
		if c.from != c.to {
			parts = append(parts, fmt.Sprintf("%s de %q para %q", c.what, c.from, c.to))
		}
	}
	for _, d := range []struct {
		verb    string
		in, out []cp.GroupLink
	}{{"ligou", now.Links, old.Links}, {"desligou", old.Links, now.Links}} {
		for _, l := range d.in {
			if !slices.Contains(d.out, l) {
				parts = append(parts, fmt.Sprintf("%s %q a %s (%s)", d.verb, l.Group, l.TeamID, l.Role))
			}
		}
	}
	const most = 20
	if extra := len(parts) - most; extra > 0 {
		parts = append(parts[:most], fmt.Sprintf("e mais %d", extra))
	}
	if len(parts) == 0 {
		return "sem mudanças"
	}
	return strings.Join(parts, "; ")
}

// Reading é o que um login disse dos grupos da pessoa.
type Reading struct {
	rules  cp.LoginGroups
	name   string
	groups []string
	// problem é por que eles não puderam ser lidos: não se sabe de que grupos ela é.
	problem string
}

// Wanted diz se o login por este provedor precisa trazer os grupos.
func (g *Groups) Wanted(ctx context.Context, provider string) (bool, error) {
	rules, err := g.store.LoginGroups(ctx, provider)
	return rules.Active(), err
}

// Read lê os grupos no token de quem o provedor acabou de autenticar.
func (g *Groups) Read(ctx context.Context, provider string, claims map[string]any) (Reading, error) {
	rules, err := g.store.LoginGroups(ctx, provider)
	if err != nil || !rules.Active() {
		return Reading{}, err
	}
	r := Reading{rules: rules}
	if r.name, err = g.provider(ctx, provider); err != nil {
		return Reading{}, err
	}
	r.groups, r.problem = groupsIn(claims, rules.Claim)
	return r, nil
}

// groupsIn lê a lista de grupos. Só uma lista de textos serve: o campo que falta, ou que
// veio de outro jeito, não quer dizer "nenhum grupo".
func groupsIn(claims map[string]any, claim string) (groups []string, problem string) {
	// O provedor que tem grupos demais para o token diz onde buscá-los, no lugar deles.
	if elsewhere, ok := claims["_claim_names"].(map[string]any); ok && elsewhere[claim] != nil {
		return nil, "o provedor não mandou os grupos, porque são demais para o token"
	}
	value, ok := claims[claim]
	if !ok {
		return nil, "o token não trouxe o campo"
	}
	list, ok := value.([]any)
	if !ok {
		return nil, "o campo não é uma lista"
	}
	groups = make([]string, 0, len(list))
	for _, v := range list {
		name, ok := v.(string)
		if !ok {
			return nil, "o campo não é uma lista de nomes"
		}
		groups = append(groups, name)
	}
	return groups, ""
}

// Role é o papel da pessoa na plataforma. from é o que o provedor já dizia; vazio mantém o
// que ela tem, e é o que vale quando não se sabe de que grupos ela é.
func (r Reading) Role(from cp.Role) cp.Role {
	switch {
	case r.rules.AdminGroup == "" || from == cp.RoleAdmin:
		return from
	case r.problem != "":
		return ""
	case slices.Contains(r.groups, r.rules.AdminGroup):
		return cp.RoleAdmin
	}
	return cp.RoleDev
}

// Follow leva a pessoa aos times dos grupos dela e a tira dos que não são mais. Sem saber
// os grupos, ninguém sai nem entra, e quem administra é avisado. Termina, com a auditoria,
// mesmo que a pessoa derrube a conexão.
func (g *Groups) Follow(ctx context.Context, person cp.User, r Reading) error {
	if r.rules.Claim == "" {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), followTime)
	defer cancel()
	provider := r.rules.Provider
	if r.problem == "" {
		if r.rules.Problem != "" {
			if err := g.store.ClearGroupsProblem(ctx, provider); err != nil {
				return err
			}
		}
		return g.teams.FollowGroups(ctx, person, provider, r.rules.Teams(r.groups))
	}
	if err := g.store.UnsureGroups(ctx, person.ID, provider); err != nil {
		return err
	}
	g.platform.Audit(ctx, person, "login.groups_unread", provider, r.name+": "+r.problem)
	now := g.now().UTC()
	notifyNow, err := g.store.NoteGroupsProblem(ctx, provider, r.problem, now, now.Add(-groupsNoticeEvery))
	if err == nil && notifyNow {
		g.platform.NotifyAdmins(ctx, fmt.Sprintf("*Grupos do login não lidos* · %s: %s. Ninguém saiu de time por isso. Confira em Configurações > Acesso.", notify.Plain(r.name), r.problem))
	}
	return err
}

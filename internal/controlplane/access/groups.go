package access

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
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
	GetUser(ctx context.Context, id string) (cp.User, error)
	ReceivedGroups(ctx context.Context, provider string) ([]cp.ReceivedGroup, error)
	GroupStanding(ctx context.Context, provider, accountID string) (cp.GroupStanding, error)
	GroupGaps(ctx context.Context, provider, accountID string, limit int) ([]string, error)
	SetGroupAdmin(ctx context.Context, accountID, provider string, admin bool) error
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
	FollowGroups(ctx context.Context, person cp.User, provider string, want map[string]cp.TeamRole, keep []string) error
}

// Groups liga os grupos de cada provedor de login aos times. Eles vêm do token de cada login
// (ADR 0053) ou do SCIM (ADR 0063), e a regra é uma só.
type Groups struct {
	store    GroupStore
	platform GroupPlatform
	teams    TeamFollower
	now      func() time.Time
	// KeptAdmin recebe quem saiu do grupo dos administradores e continua sendo, porque é o
	// último que entra; nil não avisa ninguém.
	KeptAdmin func(ctx context.Context, provider string, person cp.User)
	// Behind recebe o acerto que as regras novas pediram e não terminou.
	Behind func(ctx context.Context, provider string, err error)

	turns sync.Map // por provedor, um chan struct{} de um lugar: um acerto dos times por vez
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
	rules, err := g.store.LoginGroups(ctx, provider)
	if err == nil {
		rules.Received, err = g.store.ReceivedGroups(ctx, provider)
	}
	return rules, err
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
	switch r.Source {
	case "", cp.GroupsFromLogin:
		r.Source, r.AdminGroupID = cp.GroupsFromLogin, ""
	case cp.GroupsFromSCIM:
	default:
		return r, fmt.Errorf("%w: os grupos vêm do login ou do SCIM", cp.ErrInvalidInput)
	}
	fromSCIM := r.Source == cp.GroupsFromSCIM
	if r.AdminGroupID, ok = cleanText(r.AdminGroupID, maxGroup); !ok {
		return r, fmt.Errorf("%w: o grupo de administradores não existe", cp.ErrInvalidInput)
	}
	if !fromSCIM && r.Claim == "" && r.AdminGroup != "" {
		return r, fmt.Errorf("%w: para um grupo dar o papel de administrador, informe o campo dos grupos", cp.ErrInvalidInput)
	}
	if len(r.Links) > maxGroupLinks {
		return r, fmt.Errorf("%w: são até %d ligações por provedor", cp.ErrInvalidInput, maxGroupLinks)
	}
	links, seen := make([]cp.GroupLink, 0, len(r.Links)), map[[2]string]bool{}
	for _, l := range r.Links {
		id, fine := cleanText(l.GroupID, maxGroup)
		if l.GroupID = id; !fromSCIM {
			l.GroupID = ""
		}
		if l.Group, ok = cleanText(l.Group, maxGroup); !ok || !fine || l.Group == "" || l.TeamID == "" || !cp.ValidTeamRole(l.Role) {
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

// SetRules troca as regras dos grupos de um provedor. Do login, valem a partir do próximo de
// cada pessoa; do SCIM, quem falta entra agora, e quem ficou sem ligação sai no próximo login.
func (g *Groups) SetRules(ctx context.Context, actor cp.User, r cp.LoginGroups) (cp.LoginGroups, error) {
	if err := cp.Authorize(actor, cp.ManageAccess, cp.OrgWide); err != nil {
		return cp.LoginGroups{}, err
	}
	name, err := g.provider(ctx, r.Provider)
	if err != nil {
		return cp.LoginGroups{}, err
	}
	old, err := g.store.LoginGroups(ctx, r.Provider)
	if err != nil {
		return cp.LoginGroups{}, err
	}
	kept := r.Source == ""
	if kept {
		r.Source, r.Revision = old.Source, cmp.Or(r.Revision, old.Revision) // a origem que se mantém é a que foi lida
	}
	if r, err = normalizeGroups(r); err != nil {
		return cp.LoginGroups{}, err
	}
	if r.Source == cp.GroupsFromSCIM && forgets(old, r, kept) {
		return cp.LoginGroups{}, fmt.Errorf("%w: os grupos deste provedor vêm do SCIM, e este pedido não diz qual foi escolhido; mande groupId em cada ligação e adminGroupId, ou source \"login\" para voltar ao token", cp.ErrConflict)
	}
	if r.Source == cp.GroupsFromSCIM && !old.SCIM {
		return cp.LoginGroups{}, fmt.Errorf("%w: ligue o SCIM deste provedor antes de usar os grupos dele", cp.ErrConflict)
	}
	if err := g.store.PutLoginGroups(ctx, r); err != nil {
		if errors.Is(err, cp.ErrNotFound) {
			err = fmt.Errorf("%w: um dos times não existe mais", cp.ErrInvalidInput)
		}
		return cp.LoginGroups{}, err
	}
	g.platform.Audit(context.WithoutCancel(ctx), actor, "login.groups_update", r.Provider, name+": "+describeGroups(old, r))
	if r.Source == cp.GroupsFromSCIM {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), followTime)
		defer cancel()
		if err := g.Sync(ctx, r.Provider, ""); err != nil && g.Behind != nil {
			g.Behind(ctx, r.Provider, err) // as regras já valem: a rotina do SCIM termina
		}
	}
	return g.Rules(context.WithoutCancel(ctx), r.Provider)
}

// forgets diz se r apagaria a escolha de um grupo recebido sem querer: a ligação, ou o grupo dos
// administradores, continua, mas sem o id. unaware é um pedido de quem não conhece a origem, e
// nele toda ligação sem o id conta.
func forgets(old, r cp.LoginGroups, unaware bool) bool {
	if r.AdminGroup != "" && r.AdminGroupID == "" && (unaware || old.AdminGroupID != "" && old.AdminGroup == r.AdminGroup) {
		return true
	}
	return slices.ContainsFunc(r.Links, func(l cp.GroupLink) bool {
		return l.GroupID == "" && (unaware || slices.ContainsFunc(old.Links, func(o cp.GroupLink) bool {
			return o.GroupID != "" && o.Group == l.Group && o.TeamID == l.TeamID
		}))
	})
}

// describeGroups diz, para a auditoria, o que mudou nas regras.
func describeGroups(old, now cp.LoginGroups) string {
	var parts []string
	if old.Stopped == cp.GroupsMoved {
		parts = append(parts, "conferiu as regras para o endereço novo do provedor")
	}
	if old.Source != now.Source {
		parts = append(parts, map[cp.GroupSource]string{cp.GroupsFromLogin: "os grupos vêm do login", cp.GroupsFromSCIM: "os grupos vêm do SCIM"}[now.Source])
	}
	for _, c := range []struct{ what, from, to string }{{"campo", old.Claim, now.Claim}, {"grupo de administradores", old.AdminGroup, now.AdminGroup}} {
		if c.from != c.to {
			parts = append(parts, fmt.Sprintf("%s de %q para %q", c.what, c.from, c.to))
		}
	}
	if old.AdminGroup == now.AdminGroup && now.AdminGroupID != "" && old.AdminGroupID != now.AdminGroupID {
		parts = append(parts, fmt.Sprintf("grupo de administradores passou a ser outro %q, recebido com o mesmo nome (%s)", now.AdminGroup, now.AdminGroupID))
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
	return rules.Active() && rules.Source != cp.GroupsFromSCIM, err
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
	if rules.Source == cp.GroupsFromSCIM {
		return r, nil // o que o token diz não conta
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
	case r.rules.AdminGroup == "" || from == cp.RoleAdmin || r.rules.Source == cp.GroupsFromSCIM: // no SCIM, quem o dá é Follow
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
	if r.rules.Provider == "" {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), followTime)
	defer cancel()
	provider := r.rules.Provider
	if r.rules.Source == cp.GroupsFromSCIM {
		return g.follow(ctx, provider, person.ID, true)
	}
	if r.problem == "" {
		if r.rules.Problem != "" {
			if err := g.store.ClearGroupsProblem(ctx, provider); err != nil {
				return err
			}
		}
		return g.teams.FollowGroups(ctx, person, provider, r.rules.Teams(r.groups), nil)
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

// syncBatch é quantas contas são acertadas a cada consulta.
const syncBatch = 100

// Sync deixa as contas de um provedor como os grupos que ele mandou por SCIM dizem; accountID
// vazio são todas. Quem sai vem antes de quem entra. Não há fila do que falta: ele sai da
// comparação com o banco, e o que parou no meio continua na próxima vez.
func (g *Groups) Sync(ctx context.Context, provider, accountID string) error {
	lock, _ := g.turns.LoadOrStore(provider, make(chan struct{}, 1))
	turn := lock.(chan struct{})
	select {
	case turn <- struct{}{}:
		defer func() { <-turn }()
	case <-ctx.Done():
		return ctx.Err()
	}
	seen := map[string]bool{}
	var errs []error
	for {
		// Os que falharam continuam pendentes, e vêm de novo.
		list, err := g.store.GroupGaps(ctx, provider, accountID, syncBatch+len(seen))
		if err != nil {
			return errors.Join(append(errs, err)...)
		}
		fresh := slices.DeleteFunc(list, func(id string) bool { return seen[id] })
		if len(fresh) == 0 {
			return errors.Join(errs...)
		}
		for _, id := range fresh {
			if err := ctx.Err(); err != nil {
				return errors.Join(append(errs, err)...)
			}
			seen[id] = true
			if err := g.follow(ctx, provider, id, false); err != nil {
				errs = append(errs, fmt.Errorf("acertar os times de %s: %w", id, err))
			}
		}
	}
}

// follow deixa uma conta como os grupos do SCIM dizem. entering diz que ela está entrando: é
// quando sai também dos times que ficaram sem ligação.
func (g *Groups) follow(ctx context.Context, provider, accountID string, entering bool) error {
	now, err := g.store.GroupStanding(ctx, provider, accountID)
	if err != nil || !now.Known {
		return err // o provedor não a mandou: não se sabe de que grupos ela é
	}
	person, err := g.store.GetUser(ctx, accountID)
	if err != nil {
		return err
	}
	if now.Admin != nil {
		err = g.followAdmin(ctx, provider, person, *now.Admin)
	}
	keep := now.Keep
	if !entering {
		keep = slices.Concat(keep, now.Unsure)
	}
	return errors.Join(err, g.teams.FollowGroups(ctx, person, provider, now.Teams, keep))
}

func (g *Groups) followAdmin(ctx context.Context, provider string, person cp.User, admin bool) error {
	role := cp.RoleDev
	if admin {
		role = cp.RoleAdmin
	}
	switch err := g.store.SetGroupAdmin(ctx, person.ID, provider, admin); {
	case errors.Is(err, cp.ErrNotFound):
		return nil // já está como o grupo diz, ou foi quem administra que lhe deu o papel
	case errors.Is(err, cp.ErrLastAdmin):
		if g.KeptAdmin != nil {
			g.KeptAdmin(ctx, provider, person)
		}
		return nil
	case err != nil:
		return err
	}
	g.platform.Audit(context.WithoutCancel(ctx), cp.Platform, "person.access", person.Email, string(role)+", pelo grupo do provedor de login")
	return nil
}

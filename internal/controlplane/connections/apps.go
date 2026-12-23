package connections

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/scm"
	"remote-agents/internal/ids"
)

// ErrTokensOff recusa um token pessoal novo onde a organização exige a aplicação.
var ErrTokensOff = fmt.Errorf("%w: a organização não aceita mais tokens pessoais; use Conectar, que abre o servidor de código para você autorizar", cp.ErrConflict)

// checkTokensAllowed recusa token novo nas contas das pessoas, se a organização
// assim decidiu. A conta de um time é um robô, que ainda não tem outra forma.
func (s *Service) checkTokensAllowed(ctx context.Context) error {
	if s.teamID != "" {
		return nil
	}
	org, err := s.store.Organization(ctx)
	if err == nil && !cp.EffectiveRules(org.Policy, nil).PersonalTokens.Value {
		err = ErrTokensOff
	}
	return err
}

// App é a aplicação como quem administra a vê. O segredo não volta.
type App struct {
	cp.CodeApp
	// Accounts é quantas contas ela autorizou.
	Accounts int `json:"accounts"`
	// InstallURL é onde se escolhem os repositórios do GitHub App.
	InstallURL string `json:"installUrl,omitempty"`
}

// AppRequest cadastra a aplicação de um servidor.
type AppRequest struct {
	Provider string `json:"provider"`
	// BaseURL vazio é o endereço sugerido do servidor.
	BaseURL      string `json:"baseUrl"`
	ClientID     string `json:"clientId"`
	ClientSecret string `json:"clientSecret"`
	// Slug é o nome do GitHub App no endereço dele, para o link de instalação.
	Slug string `json:"slug"`
}

// AppPatch traz só o que muda. O servidor e o id não mudam: os tokens que as
// contas têm são da aplicação que os emitiu.
type AppPatch struct {
	ClientSecret *string `json:"clientSecret"`
	Slug         *string `json:"slug"`
}

// AppOption é um servidor em que a pessoa conecta a conta sem colar um token.
type AppOption struct {
	ID         string `json:"id"`
	Provider   string `json:"provider"`
	BaseURL    string `json:"baseUrl"`
	InstallURL string `json:"installUrl,omitempty"`
}

// Options é o que a pessoa pode escolher ao conectar uma conta.
type Options struct {
	Items []Server    `json:"items"`
	Apps  []AppOption `json:"apps"`
	// TokensOff diz que a organização não aceita token pessoal novo.
	TokensOff bool `json:"tokensOff"`
}

// Options são os servidores, as aplicações e a regra da organização.
func (s *Service) Options(ctx context.Context) (Options, error) {
	apps, err := s.store.CodeApps(ctx)
	if err != nil {
		return Options{}, err
	}
	org, err := s.store.Organization(ctx)
	if err != nil {
		return Options{}, err
	}
	out := Options{Items: s.Servers(), Apps: []AppOption{}, TokensOff: !cp.EffectiveRules(org.Policy, nil).PersonalTokens.Value}
	for _, a := range apps {
		out.Apps = append(out.Apps, AppOption{ID: a.ID, Provider: a.Provider, BaseURL: a.BaseURL, InstallURL: a.InstallURL()})
	}
	return out, nil
}

// Apps lista as aplicações.
func (s *Service) Apps(ctx context.Context, user cp.User) ([]App, error) {
	if err := cp.Authorize(user, cp.ManageAccess, cp.OrgWide); err != nil {
		return nil, err
	}
	apps, err := s.store.CodeApps(ctx)
	if err != nil {
		return nil, err
	}
	uses, err := s.store.CodeAppUses(ctx)
	if err != nil {
		return nil, err
	}
	out := []App{}
	for _, a := range apps {
		out = append(out, App{CodeApp: a, Accounts: uses[a.ID], InstallURL: a.InstallURL()})
	}
	return out, nil
}

func (s *Service) app(ctx context.Context, user cp.User, id string) (App, error) {
	apps, err := s.Apps(ctx, user)
	if err != nil {
		return App{}, err
	}
	i := slices.IndexFunc(apps, func(a App) bool { return a.ID == id })
	if i < 0 {
		return App{}, cp.ErrNotFound
	}
	return apps[i], nil
}

// CreateApp cadastra a aplicação de um servidor de código.
func (s *Service) CreateApp(ctx context.Context, user cp.User, req AppRequest) (App, error) {
	if err := cp.Authorize(user, cp.ManageAccess, cp.OrgWide); err != nil {
		return App{}, err
	}
	p, ok := s.scm.ByID(req.Provider)
	if !ok {
		return App{}, fmt.Errorf("%w: servidor de código desconhecido: %q", cp.ErrInvalidInput, req.Provider)
	}
	if req.BaseURL == "" {
		req.BaseURL = p.BaseURL
	}
	a := cp.CodeApp{ID: ids.New("app-"), Provider: p.ID}
	secret := ""
	err := errors.Join(
		into(&a.BaseURL)(cleanBase(req.BaseURL)), into(&a.ClientID)(cleanKey("id", req.ClientID)),
		into(&secret)(cleanKey("segredo", req.ClientSecret)), into(&a.Slug)(cleanSlug(p.ID, req.Slug)),
	)
	if err != nil {
		return App{}, err
	}
	// O segredo primeiro: uma aplicação sem ele recusaria todo mundo.
	if err := s.vault.SetCodeAppSecret(ctx, a.ID, secret); err != nil {
		return App{}, fmt.Errorf("%w: %w", cp.ErrSecretsUnavailable, err)
	}
	if err := s.store.CreateCodeApp(ctx, a); err != nil {
		if undoErr := s.vault.DeleteCodeAppSecret(context.WithoutCancel(ctx), a.ID); undoErr != nil {
			s.log.WarnContext(ctx, "o segredo de uma aplicação não cadastrada ficou no cofre", "aplicacao", a.ID, "erro", undoErr)
		}
		if errors.Is(err, cp.ErrConflict) {
			err = fmt.Errorf("%w: %s já tem uma aplicação; apague-a para cadastrar outra", cp.ErrConflict, scm.Host(a.BaseURL))
		}
		return App{}, err
	}
	s.audit.Audit(ctx, user, "code_app.create", a.ID, describeApp(a))
	return s.app(ctx, user, a.ID)
}

// UpdateApp troca o segredo ou o nome do App.
func (s *Service) UpdateApp(ctx context.Context, user cp.User, id string, p AppPatch) (App, error) {
	a, err := s.app(ctx, user, id)
	if err != nil {
		return App{}, err
	}
	did := ""
	if p.Slug != nil {
		slug, err := cleanSlug(a.Provider, *p.Slug)
		if err == nil {
			err = s.store.SetCodeAppSlug(ctx, id, slug)
		}
		if err != nil {
			return App{}, err
		}
		did += ", nome " + slug
	}
	if p.ClientSecret != nil {
		secret, err := cleanKey("segredo", *p.ClientSecret)
		if err != nil {
			return App{}, err
		}
		if err := s.vault.SetCodeAppSecret(ctx, id, secret); err != nil {
			return App{}, fmt.Errorf("%w: %w", cp.ErrSecretsUnavailable, err)
		}
		did += ", segredo trocado"
	}
	s.audit.Audit(ctx, user, "code_app.update", id, describeApp(a.CodeApp)+did)
	return s.app(ctx, user, id)
}

// DeleteApp apaga a aplicação. As contas dela ficam, e pedem para conectar de
// novo: sem o segredo, ninguém renova nem revoga os tokens que elas têm.
func (s *Service) DeleteApp(ctx context.Context, user cp.User, id string) error {
	a, err := s.app(ctx, user, id)
	if err != nil {
		return err
	}
	if err := s.vault.DeleteCodeAppSecret(ctx, id); err != nil {
		return fmt.Errorf("%w: %w", cp.ErrSecretsUnavailable, err)
	}
	owners, err := s.store.DeleteCodeApp(ctx, id)
	if err != nil {
		return err
	}
	s.audit.Audit(ctx, user, "code_app.delete", id, fmt.Sprintf("%s, contas a conectar de novo=%d", describeApp(a.CodeApp), len(owners)))
	slices.Sort(owners)
	for _, owner := range slices.Compact(owners) {
		s.tellReconnect(owner, a.BaseURL)
	}
	return nil
}

func describeApp(a cp.CodeApp) string { return scm.Host(a.BaseURL) + ": " + a.ClientID }

// into grava em to o valor conferido e devolve só o erro.
func into(to *string) func(string, error) error {
	return func(value string, err error) error {
		*to = value
		return err
	}
}

const maxKey = 512

func cleanKey(what, value string) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" || len(value) > maxKey || strings.ContainsFunc(value, func(r rune) bool { return r <= ' ' || r > '~' }) {
		return "", fmt.Errorf("%w: informe o %s da aplicação como o servidor de código o mostra", cp.ErrInvalidInput, what)
	}
	return value, nil
}

var slugPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,99}$`)

func cleanSlug(provider, slug string) (string, error) {
	slug = strings.TrimSpace(slug)
	switch {
	case slug == "":
		return "", nil
	case provider != cp.ProviderGitHub:
		return "", fmt.Errorf("%w: só o GitHub App tem um nome no endereço", cp.ErrInvalidInput)
	case !slugPattern.MatchString(slug):
		return "", fmt.Errorf("%w: o nome do App é o fim do endereço dele, como acme-agentes", cp.ErrInvalidInput)
	}
	return slug, nil
}

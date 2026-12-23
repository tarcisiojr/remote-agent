package connections

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/scm"
)

// Este arquivo põe a instalação de um GitHub App como robô de um time. O número de uma
// instalação não é segredo: quem a escolhe prova, com a própria conta conectada pelo
// mesmo App, que administra cada repositório que entrega ao time.

const (
	// maxProofPages é quantas páginas de repositórios se lê de uma instalação.
	maxProofPages = 50
	// maxInstallRepos é quantos repositórios a escolha mostra.
	maxInstallRepos = 1000
	// searchFor é quanto uma busca reaproveita a leitura da instalação: quem digita faz
	// várias seguidas. A prova nunca a usa.
	searchFor = 15 * time.Second
)

// ErrNotProved recusa a instalação ou o repositório que a pessoa não provou administrar.
var ErrNotProved = fmt.Errorf("%w: falta a prova de que você administra os repositórios", cp.ErrInvalidInput)

// InstallRequest cadastra no time a conta de um App instalado.
type InstallRequest struct {
	AppID          string   `json:"appId"`
	InstallationID int64    `json:"installationId"`
	Name           string   `json:"name"`
	Scopes         []string `json:"scopes"`
	Default        bool     `json:"default"`
	// Repositories são os repositórios, um a um: nem grupos nem todos.
	Repositories *cp.RepoRule `json:"repositories"`
}

// ReinstallRequest passa uma conta do time para a instalação de um App, ou confirma a que
// ela já usa. A conta continua a mesma para as sandboxes e os gatilhos.
type ReinstallRequest struct {
	AppID          string `json:"appId"`
	InstallationID int64  `json:"installationId"`
	// Repositories é a lista inteira, provada de novo.
	Repositories *cp.RepoRuleChange `json:"repositories"`
	// Confirm aceita que a conta passe a agir como outro usuário.
	Confirm bool `json:"confirm"`
}

// AppInstallations é uma aplicação que os times podem usar, com as instalações que a
// pessoa alcança.
type AppInstallations struct {
	AppOption
	// Connected diz que a pessoa tem a própria conta conectada por esta aplicação: sem
	// ela, não há como provar nada.
	Connected     bool            `json:"connected"`
	Installations []InstalledHere `json:"installations"`
	// Problem diz por que as instalações desta aplicação não foram lidas. As das outras
	// aplicações continuam na resposta.
	Problem string `json:"problem,omitempty"`
}

// InstalledHere é uma instalação para a pessoa escolher.
type InstalledHere struct {
	ID        int64  `json:"id"`
	Account   string `json:"account"`
	Suspended bool   `json:"suspended"`
}

// AdministeredRepos são os repositórios de uma instalação que a pessoa administra.
type AdministeredRepos struct {
	// Items são caminhos, como acme/api.
	Items []string `json:"items"`
	// More diz que há outros além destes.
	More bool `json:"more"`
}

// Installations são as aplicações com chave e onde a pessoa as alcança.
func (s *Service) Installations(ctx context.Context, user cp.User) ([]AppInstallations, error) {
	if _, _, err := s.blank(ctx, user); err != nil {
		return nil, err
	}
	apps, err := s.store.CodeApps(ctx)
	if err != nil {
		return nil, err
	}
	conns, err := s.store.ListConnections(ctx, user.ID)
	if err != nil {
		return nil, err
	}
	out := []AppInstallations{}
	for _, a := range apps {
		p, ok := s.scm.ByID(a.Provider)
		if !a.HasKey || !ok || p.Installations == nil {
			continue
		}
		item := AppInstallations{AppOption: optionOf(a)}
		if item.Connected, item.Installations, err = s.reachedBy(ctx, conns, p, a); err != nil {
			s.log.WarnContext(ctx, "as instalações do App não foram lidas", "aplicacao", a.ID, "erro", err)
			item.Problem, item.Installations = err.Error(), []InstalledHere{}
		}
		out = append(out, item)
	}
	return out, nil
}

// reachedBy são as instalações da aplicação que a pessoa das contas dadas alcança.
func (s *Service) reachedBy(ctx context.Context, conns []cp.Connection, p scm.Provider, app cp.CodeApp) (connected bool, out []InstalledHere, err error) {
	tokens, err := s.personTokens(ctx, conns, app)
	if err != nil {
		return false, nil, err
	}
	out = []InstalledHere{}
	for _, token := range tokens {
		list, err := p.Installations.PersonInstallations(ctx, app.BaseURL, token)
		if err != nil {
			return true, nil, rejected(p, err)
		}
		for _, in := range list {
			if !slices.ContainsFunc(out, func(o InstalledHere) bool { return o.ID == in.ID }) {
				out = append(out, InstalledHere{in.ID, in.Account, in.Suspended})
			}
		}
	}
	return len(tokens) > 0, out, nil
}

// InstallationRepositories são os repositórios da instalação que a pessoa administra.
func (s *Service) InstallationRepositories(ctx context.Context, user cp.User, appID string, id int64) (AdministeredRepos, error) {
	if _, _, err := s.blank(ctx, user); err != nil {
		return AdministeredRepos{}, err
	}
	p, app, _, err := s.chosenApp(ctx, appID)
	if err != nil {
		return AdministeredRepos{}, err
	}
	return s.administered(ctx, user, p, app, id)
}

// chosenApp é a aplicação que a pessoa escolheu na tela.
func (s *Service) chosenApp(ctx context.Context, id string) (scm.Provider, cp.CodeApp, scm.AppKey, error) {
	p, app, key, err := s.appKey(ctx, id)
	if errors.Is(err, cp.ErrNotFound) {
		err = fmt.Errorf("%w: a aplicação escolhida não existe mais; recarregue a página", cp.ErrInvalidInput)
	}
	return p, app, key, err
}

func (s *Service) administered(ctx context.Context, user cp.User, p scm.Provider, app cp.CodeApp, id int64) (AdministeredRepos, error) {
	out := AdministeredRepos{Items: []string{}}
	more, err := s.eachAdministered(ctx, user, p, app, id, func(r scm.PersonRepo) bool {
		if len(out.Items) == maxInstallRepos {
			return false
		}
		if !slices.Contains(out.Items, r.Path) {
			out.Items = append(out.Items, r.Path)
		}
		return true
	})
	out.More = more
	slices.SortFunc(out.Items, func(a, b string) int { return strings.Compare(strings.ToLower(a), strings.ToLower(b)) })
	return out, err
}

// personTokens são os acessos conseguidos por esta aplicação, entre as contas da pessoa.
// Uma conta parada não prova nada, e a falta de uma não é erro.
func (s *Service) personTokens(ctx context.Context, conns []cp.Connection, app cp.CodeApp) ([]string, error) {
	var out []string
	for _, c := range conns {
		if c.Auth != cp.AuthOAuth || c.AppID != app.ID || c.BaseURL != app.BaseURL || c.Reconnect != "" {
			continue
		}
		token, err := s.ConnectionToken(ctx, c)
		var missing *cp.AccountMissingError
		if errors.As(err, &missing) {
			continue
		}
		if err != nil {
			return nil, cp.TokenError(err)
		}
		if token != "" {
			out = append(out, token)
		}
	}
	return out, nil
}

// eachAdministered passa por visit os repositórios da instalação que a pessoa administra,
// até ela devolver false. more diz que sobraram outros.
func (s *Service) eachAdministered(ctx context.Context, user cp.User, p scm.Provider, app cp.CodeApp, id int64, visit func(scm.PersonRepo) bool) (more bool, err error) {
	conns, err := s.store.ListConnections(ctx, user.ID)
	if err != nil {
		return false, err
	}
	tokens, err := s.personTokens(ctx, conns, app)
	if err != nil {
		return false, err
	}
	if len(tokens) == 0 {
		return false, fmt.Errorf("%w; conecte antes a sua conta de %s em Configurações → Contas de código, autorizando a aplicação, e volte aqui", ErrNotProved, scm.Host(app.BaseURL))
	}
	for _, token := range tokens {
		next := true
		for page := 1; next; page++ {
			if page > maxProofPages {
				return true, nil
			}
			var repos []scm.PersonRepo
			repos, next, err = p.Installations.PersonRepos(ctx, app.BaseURL, token, id, page)
			if status := scm.StatusOf(err); status == http.StatusNotFound || status == http.StatusForbidden && !errors.Is(err, scm.ErrRateLimited) {
				break // esta conta não alcança a instalação
			}
			if err != nil {
				return false, rejected(p, err)
			}
			for _, r := range repos {
				if r.Admin && r.ID != 0 && scm.CleanPath(r.Path) && !visit(r) {
					return true, nil
				}
			}
		}
	}
	return false, nil
}

// prove confere que a pessoa administra cada entrada, pela instalação dada, e devolve o
// número de cada repositório; ver cp.Connection.RepoIDs.
func (s *Service) prove(ctx context.Context, user cp.User, p scm.Provider, app cp.CodeApp, id int64, entries []string) (map[string]int64, error) {
	left, proved := map[string]string{}, map[string]int64{} // sem diferenciar maiúsculas, como o servidor
	for _, entry := range entries {
		path := entryPath(entry)
		if strings.Count(path, "/") != 1 {
			return nil, fmt.Errorf("%w: a conta por App trabalha só em repositórios escolhidos um a um, e %q não é um", cp.ErrInvalidInput, path)
		}
		left[strings.ToLower(path)] = path
	}
	if len(left) == 0 {
		return nil, fmt.Errorf("%w: escolha pelo menos um repositório", cp.ErrInvalidInput)
	}
	more, err := s.eachAdministered(ctx, user, p, app, id, func(r scm.PersonRepo) bool {
		path := strings.ToLower(r.Path)
		if _, ok := left[path]; ok {
			proved[path] = r.ID
			delete(left, path)
		}
		return len(left) > 0
	})
	if err != nil {
		return nil, err
	}
	for _, path := range left {
		if more {
			return nil, fmt.Errorf("%w; a instalação em %s tem repositórios demais, e %s não apareceu entre os conferidos", ErrNotProved, scm.Host(app.BaseURL), path)
		}
		return nil, fmt.Errorf("%w; em %s, você não administra %s, ou o App não está instalado nele", ErrNotProved, scm.Host(app.BaseURL), path)
	}
	return proved, nil
}

// installed confere a prova e a instalação, e diz como que usuário a conta vai agir.
func (s *Service) installed(ctx context.Context, user cp.User, p scm.Provider, app cp.CodeApp, key scm.AppKey, id int64, rule cp.RepoRule) (*authorized, error) {
	if rule.All {
		return nil, fmt.Errorf("%w: a conta por App trabalha só em repositórios escolhidos um a um", cp.ErrInvalidInput)
	}
	// A prova primeiro: sem ela, nada se diz da instalação.
	repos, err := s.prove(ctx, user, p, app, id, rule.Only)
	if err != nil {
		return nil, err
	}
	in, err := p.Installations.Installation(ctx, key, id)
	switch {
	case scm.StatusOf(err) == http.StatusNotFound:
		return nil, fmt.Errorf("%w: o App não está mais instalado aí", cp.ErrInvalidInput)
	case err != nil:
		return nil, s.keyRejected(p, err)
	case in.Suspended:
		return nil, fmt.Errorf("%w: a instalação do App em %s está suspensa; reative-a em %s e tente de novo", cp.ErrConflict, in.Account, scm.Host(app.BaseURL))
	case in.AppSlug == "":
		return nil, rejected(p, errors.New("ele não disse o nome do App"))
	}
	if in.AppSlug != app.Slug {
		if err := s.store.SetCodeAppKey(ctx, app.ID, in.AppSlug); err != nil {
			return nil, err
		}
	}
	return &authorized{base: app.BaseURL, username: in.Login(), appID: app.ID, installation: id, repos: repos}, nil
}

// keyRejected explica a quem administra a recusa de um pedido assinado pelo App.
func (s *Service) keyRejected(p scm.Provider, err error) error {
	switch status := scm.StatusOf(err); {
	case errors.Is(err, scm.ErrBadKey):
		return fmt.Errorf("%w: %w", cp.ErrInvalidInput, err)
	case status == http.StatusUnauthorized || status == http.StatusNotFound:
		return fmt.Errorf("%w: o %s recusou a chave privada; confira se ela é deste App e se ainda está na página dele", cp.ErrInvalidInput, p.Name)
	}
	return rejected(p, err)
}

// Install cadastra no time a conta de um App instalado.
func (s *Service) Install(ctx context.Context, user cp.User, req InstallRequest) (cp.Connection, error) {
	if _, _, err := s.blank(ctx, user); err != nil {
		return cp.Connection{}, err
	}
	p, app, key, err := s.chosenApp(ctx, req.AppID)
	if err != nil {
		return cp.Connection{}, err
	}
	as := Request{Provider: app.Provider, BaseURL: app.BaseURL, Name: req.Name, Scopes: req.Scopes, Default: req.Default, Repositories: req.Repositories}
	c, limit, err := s.draft(ctx, user, as)
	if err != nil {
		return cp.Connection{}, err
	}
	given, err := s.installed(ctx, user, p, app, key, req.InstallationID, c.Repositories)
	if err != nil {
		return cp.Connection{}, err
	}
	given.fill(&c)
	return s.create(ctx, user, c, limit, credential{installation: req.InstallationID}, as)
}

// Reinstall passa a conta do time para a instalação ou confirma a que ela já usa.
func (s *Service) Reinstall(ctx context.Context, user cp.User, id string, req ReinstallRequest) (cp.Connection, error) {
	c, err := s.get(ctx, user, cp.EditConnection, id)
	if err != nil {
		return cp.Connection{}, err
	}
	if _, _, err := s.blank(ctx, user); err != nil { // as contas de time podem estar desligadas
		return cp.Connection{}, err
	}
	p, app, key, err := s.chosenApp(ctx, req.AppID)
	if err != nil {
		return cp.Connection{}, err
	}
	if app.Provider != c.Provider || app.BaseURL != c.BaseURL {
		return cp.Connection{}, fmt.Errorf("%w: a aplicação é de outro servidor; cadastre outra conta para ele", cp.ErrInvalidInput)
	}
	if req.Repositories == nil {
		return cp.Connection{}, fmt.Errorf("%w: diga em quais repositórios a conta pode ser usada", cp.ErrInvalidInput)
	}
	rule, err := req.Repositories.Rule().Clean(c.BaseURL)
	if err != nil {
		return cp.Connection{}, err
	}
	given, err := s.installed(ctx, user, p, app, key, req.InstallationID, rule)
	if err != nil {
		return cp.Connection{}, err
	}
	return s.update(ctx, user, id, Patch{Repositories: req.Repositories, Confirm: req.Confirm}, given)
}

// checkAdded exige a prova do repositório que entra na lista de uma conta por App, e devolve
// os números dos que ficam nela. Tirar um não pede nada.
func (s *Service) checkAdded(ctx context.Context, user cp.User, old, c cp.Connection) (map[string]int64, error) {
	if c.Repositories.All {
		return nil, fmt.Errorf("%w: a conta por App trabalha só em repositórios escolhidos um a um", cp.ErrInvalidInput)
	}
	added := slices.DeleteFunc(slices.Clone(c.Repositories.Only), func(entry string) bool {
		return slices.ContainsFunc(old.Repositories.Only, func(o string) bool { return strings.EqualFold(o, entry) })
	})
	stay := map[string]int64{}
	for _, entry := range c.Repositories.Only {
		path := strings.ToLower(entryPath(entry))
		if id, ok := old.RepoIDs[path]; ok {
			stay[path] = id
		}
	}
	if len(added) == 0 {
		return stay, nil
	}
	p, app, _, err := s.appKey(ctx, c.AppID)
	if errors.Is(err, cp.ErrNotFound) {
		return nil, cp.ReconnectNeeded(c)
	}
	if err != nil {
		return nil, err
	}
	proved, err := s.prove(ctx, user, p, app, c.InstallationID, added)
	maps.Copy(stay, proved)
	return stay, err
}

// installedRepositories procura entre os repositórios da conta por App. Quem cuida do time
// também vê os que administra na instalação, para pôr na lista.
func (s *Service) installedRepositories(ctx context.Context, user cp.User, c cp.Connection, q RepoSearch) (RepoResults, error) {
	paths, more := []string{}, false
	add := func(path string) {
		if strings.Contains(strings.ToLower(path), strings.ToLower(q.Term)) && !slices.ContainsFunc(paths, func(p string) bool { return strings.EqualFold(p, path) }) {
			paths = append(paths, path)
		}
	}
	for _, entry := range c.Repositories.Only {
		add(entryPath(entry))
	}
	if cp.Can(user, cp.ManageTeamAccounts, c.Resource()) {
		found, err := s.recentlyAdministered(ctx, user, c)
		for _, path := range found.Items {
			add(path)
		}
		more = found.More
		if err != nil { // a lista da conta continua servindo a quem abre uma sandbox
			s.log.WarnContext(ctx, "os repositórios da instalação não foram lidos", "conexao", c.ID, "erro", err)
		}
	}
	out, err := s.found(ctx, c, c.TeamID, paths)
	out.More = more
	return out, err
}

// searchKey é de quem e de onde é uma leitura guardada para a busca.
type searchKey struct {
	user, app    string
	installation int64
}

type searched struct {
	repos AdministeredRepos
	until time.Time
}

// recentlyAdministered são os repositórios que a pessoa administra na instalação da conta,
// lidos agora ou há pouco.
func (s *Service) recentlyAdministered(ctx context.Context, user cp.User, c cp.Connection) (AdministeredRepos, error) {
	key, now := searchKey{user.ID, c.AppID, c.InstallationID}, s.oauth.Now()
	s.installs.mu.Lock()
	maps.DeleteFunc(s.installs.searched, func(_ searchKey, v searched) bool { return !now.Before(v.until) })
	last, ok := s.installs.searched[key]
	s.installs.mu.Unlock()
	if ok {
		return last.repos, nil
	}
	p, app, _, err := s.appKey(ctx, c.AppID)
	if err != nil {
		return AdministeredRepos{}, err
	}
	found, err := s.administered(ctx, user, p, app, c.InstallationID)
	if err != nil {
		return AdministeredRepos{}, err
	}
	s.installs.mu.Lock()
	defer s.installs.mu.Unlock()
	s.installs.searched[key] = searched{found, now.Add(searchFor)}
	return found, nil
}

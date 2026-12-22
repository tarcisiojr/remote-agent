package controlplane

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"remote-agents/internal/controlplane/scm"
)

// Este arquivo é o único lugar que decide em quais repositórios a plataforma
// trabalha: Accounts.checkRules. Todo caminho até uma credencial passa por ela.

// RepoRule diz em quais repositórios um nível (a organização, um time ou uma
// conta de código) deixa os agentes trabalharem. Os níveis valem todos juntos.
// O valor zero não deixa nenhum: uma regra esquecida nunca abre a lista.
type RepoRule struct {
	All bool `json:"all"`
	// Only são os repositórios e grupos liberados, como "gitlab.com/acme" ou
	// "github.com/acme/api". Um servidor sem ponto no nome leva "https://", para
	// não ser lido como um grupo. Só vale sem All; vazia, recusa todos.
	Only []string `json:"only"`
}

// RepoRuleChange troca uma lista por outra.
type RepoRuleChange struct {
	All  bool     `json:"all"`
	Only []string `json:"only"`
	// Previous é a lista que a pessoa viu: se outra já está em vigor, a troca é
	// recusada, para não reabrir o que alguém acabou de fechar.
	Previous RepoRule `json:"previous"`
}

// Rule é a lista nova.
func (c RepoRuleChange) Rule() RepoRule { return RepoRule{All: c.All, Only: c.Only} }

// repoRuleInput é uma regra como ela chega: sem um dos campos, não dá para saber
// se a pessoa quis abrir ou fechar.
type repoRuleInput struct {
	All  *bool     `json:"all"`
	Only *[]string `json:"only"`
}

func (in repoRuleInput) rule() (RepoRule, error) {
	if in.All == nil || in.Only == nil {
		return RepoRule{}, fmt.Errorf("%w: na lista de repositórios, informe all e only", ErrInvalidInput)
	}
	return RepoRule{All: *in.All, Only: *in.Only}, nil
}

// UnmarshalJSON exige os dois campos.
func (r *RepoRule) UnmarshalJSON(data []byte) error {
	var in repoRuleInput
	err := decodeStrict(data, &in)
	if err == nil {
		*r, err = in.rule()
	}
	return err
}

// UnmarshalJSON exige também a lista que está em vigor.
func (c *RepoRuleChange) UnmarshalJSON(data []byte) error {
	var in struct {
		repoRuleInput
		Previous *RepoRule `json:"previous"`
	}
	if err := decodeStrict(data, &in); err != nil {
		return err
	}
	r, err := in.rule()
	if err != nil {
		return err
	}
	if in.Previous == nil {
		return fmt.Errorf("%w: informe em previous a lista que está em vigor", ErrInvalidInput)
	}
	*c = RepoRuleChange{r.All, r.Only, *in.Previous}
	return nil
}

func decodeStrict(data []byte, v any) error {
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	return d.Decode(v)
}

// ErrRepoRuleChanged recusa a troca de uma lista que não é mais a que se viu.
var ErrRepoRuleChanged = fmt.Errorf("%w: a lista de repositórios mudou desde que você a abriu; confira como ela está e mude de novo", ErrConflict)

// AllRepos não restringe nada.
var AllRepos = RepoRule{All: true, Only: []string{}}

const (
	// maxRepoEntries limita cada lista.
	maxRepoEntries  = 200
	maxRepoEntryLen = 255
)

// Allows diz se a regra deixa trabalhar no repositório. Um endereço escrito de
// um jeito que o servidor poderia entender de outro ("..", "%2F") só passa se a
// regra libera todos.
func (r RepoRule) Allows(repoURL string) bool {
	if r.All {
		return true
	}
	u, err := url.Parse(repoURL)
	if err != nil || strings.Contains(u.EscapedPath(), "%") || !scm.CleanPath(scm.RepoPath(repoURL)) {
		return false
	}
	entries := make([]string, len(r.Only))
	for i, entry := range r.Only {
		entries[i] = strings.TrimPrefix(entry, "https://")
	}
	return prefixReach(entries, RepoName(repoURL)) > 0
}

// Equal diz se as duas regras são a mesma.
func (r RepoRule) Equal(o RepoRule) bool { return r.All == o.All && slices.Equal(r.Only, o.Only) }

// RepoName é como as listas e as mensagens escrevem um repositório:
// "servidor/caminho", com a porta quando não é a padrão.
func RepoName(repoURL string) string { return scm.Host(repoURL) + "/" + scm.RepoPath(repoURL) }

// Clean confere a regra e a escreve de um jeito só. server é o endereço da conta
// de código, a única de que a lista dela fala; vazio aceita qualquer servidor.
func (r RepoRule) Clean(server string) (RepoRule, error) {
	if r.All {
		if len(r.Only) > 0 {
			return RepoRule{}, fmt.Errorf("%w: escolha todos os repositórios ou só os da lista", ErrInvalidInput)
		}
		return AllRepos, nil
	}
	out := RepoRule{Only: []string{}}
	for _, raw := range r.Only {
		entry, err := cleanRepoEntry(raw, scm.Host(server))
		if err != nil {
			return RepoRule{}, err
		}
		if !slices.ContainsFunc(out.Only, func(o string) bool { return strings.EqualFold(o, entry) }) {
			out.Only = append(out.Only, entry)
		}
	}
	if len(out.Only) > maxRepoEntries {
		return RepoRule{}, fmt.Errorf("%w: até %d repositórios ou grupos por lista", ErrInvalidInput, maxRepoEntries)
	}
	return out, nil
}

// repoServer é o endereço de um servidor, com a porta se houver.
var repoServer = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.-]*(:[0-9]{1,5})?$`)

// cleanRepoEntry aceita "servidor/caminho" ou a URL do repositório. Na lista de
// uma conta (host), o servidor pode faltar.
func cleanRepoEntry(raw, host string) (string, error) {
	invalid := fmt.Errorf("%w: %q não é um repositório nem um grupo (ex.: gitlab.example.com/acme ou github.com/acme/api)", ErrInvalidInput, raw)
	entry := strings.TrimSpace(raw)
	entry, isURL := strings.CutPrefix(entry, "https://")
	first, _, _ := strings.Cut(entry, "/")
	named := namesServer(first)
	if host != "" {
		// Na conta, só o servidor dela é servidor: um grupo pode ter ponto no nome.
		name, _, _ := strings.Cut(host, ":")
		named = strings.EqualFold(first, name) || strings.Contains(first, ":")
	}
	if !isURL && !named && host != "" {
		entry, named = host+"/"+entry, true
	}
	u, err := url.Parse("https://" + entry)
	if err != nil || !named && !isURL || len(entry) > maxRepoEntryLen || !repoServer.MatchString(u.Host) || u.User != nil || strings.ContainsAny(entry, "?#%") {
		return "", invalid
	}
	server, path := scm.Host(u.String()), scm.RepoPath(u.String())
	if !scm.CleanPath(path) || slices.Contains(strings.Split(path, "/"), "-") { // "/-/" é uma página do GitLab
		return "", invalid
	}
	if host != "" && server != host {
		return "", fmt.Errorf("%w: a lista desta conta só aceita repositórios de %s", ErrInvalidInput, host)
	}
	if host == "" && !namesServer(server) {
		return "https://" + server + "/" + path, nil // relida, a entrada continua a mesma
	}
	return server + "/" + path, nil
}

// namesServer diz se o começo de uma entrada só pode ser um servidor.
func namesServer(first string) bool {
	return strings.ContainsAny(first, ".:") || strings.EqualFold(first, "localhost")
}

// Quem pode recusar um repositório.
const (
	RepoLevelOrganization = "organization"
	RepoLevelTeam         = "team"
	RepoLevelConnection   = "connection"
	// RepoLevelTeamConnection é a lista da conta de um time.
	RepoLevelTeamConnection = "team_connection"
	// RepoLevelTeamAccounts é a regra que desliga as contas de time.
	RepoLevelTeamAccounts = "team_accounts"
)

// RepoDeniedError é a recusa de um repositório fora da lista de um dos níveis.
type RepoDeniedError struct {
	Level string // o nível que recusou
	Repo  string // servidor/caminho
}

// Error diz quem recusou e quem pode mudar. Não diz o nome da conta: a mensagem
// chega ao time pelo gatilho.
func (e *RepoDeniedError) Error() string {
	switch e.Level {
	case RepoLevelOrganization:
		return "a organização não deixa os agentes trabalharem em " + e.Repo + "; quem administra a plataforma pode liberá-lo"
	case RepoLevelTeam:
		return "o time não deixa os agentes trabalharem em " + e.Repo + "; quem administra a plataforma pode liberá-lo"
	case RepoLevelTeamConnection:
		return "a conta de código do time não está liberada para " + e.Repo + "; quem cuida do time pode liberá-lo em Times"
	case RepoLevelTeamAccounts:
		return teamAccountsOff
	}
	return "a conta de código não está liberada para " + e.Repo + "; quem é dono dela pode liberá-lo em Configurações, em Contas de código"
}

// RepoDenied diz se err é a recusa de um repositório.
func RepoDenied(err error) bool {
	var denied *RepoDeniedError
	return errors.As(err, &denied)
}

// RepoUse é o trabalho de um recurso num repositório: de quem, em que time e com
// que conta. ConnectionID vazio é a regra automática; TeamID vazio, pessoal.
type RepoUse struct {
	OwnerID, TeamID, ConnectionID, RepoURL string
	// New é o recurso que a pessoa está criando agora: só ele começa com uma
	// conta do time sem que alguém a escolha. O que já existe não muda de conta.
	New bool
	// Unattended é o trabalho de um gatilho ou agendamento. Num novo, do time, a
	// conta do time vem antes da pessoal.
	Unattended bool
	// ByToken é o pedido de um token de API, que não alcança as contas do time.
	ByToken bool
}

// RepoUse é o repositório em que a sandbox trabalha.
func (sb Sandbox) RepoUse() RepoUse {
	return RepoUse{OwnerID: sb.OwnerID, TeamID: sb.TeamID, ConnectionID: sb.ConnectionID, RepoURL: sb.RepoURL, Unattended: sb.OriginTask != "" || sb.Pool != ""}
}

// RepoUse é o repositório em que o gatilho trabalha.
func (t Trigger) RepoUse() RepoUse {
	return RepoUse{OwnerID: t.OwnerID, TeamID: t.TeamID, ConnectionID: t.ConnectionID, RepoURL: t.RepoURL, Unattended: true}
}

// checkRules decide se a organização, o time e a conta deixam trabalhar no
// repositório. c é nil enquanto não há conta escolhida.
func (a *Accounts) checkRules(ctx context.Context, use RepoUse, c *Connection) error {
	if use.RepoURL == "" {
		return nil
	}
	org, err := a.store.OrganizationRepos(ctx)
	if err != nil {
		return err
	}
	if !org.Allows(use.RepoURL) {
		return &RepoDeniedError{RepoLevelOrganization, RepoName(use.RepoURL)}
	}
	if use.TeamID != "" {
		team, err := a.store.TeamRepos(ctx, use.TeamID)
		if err != nil {
			return err
		}
		if !team.Allows(use.RepoURL) {
			return &RepoDeniedError{RepoLevelTeam, RepoName(use.RepoURL)}
		}
	}
	if c != nil && !c.Repositories.Allows(use.RepoURL) {
		level := RepoLevelConnection
		if c.TeamID != "" {
			level = RepoLevelTeamConnection
		}
		return &RepoDeniedError{level, RepoName(use.RepoURL)}
	}
	return nil
}

// CheckRepo diz se o recurso pode trabalhar no repositório dele, sem ler o cofre
// nem escolher uma conta para ele. A falta de conta não é uma recusa.
func (a *Accounts) CheckRepo(ctx context.Context, use RepoUse) error {
	_, err := a.Connection(ctx, use)
	var missing *AccountMissingError
	if errors.As(err, &missing) {
		return nil
	}
	return err
}

// CheckShared confere só as listas da organização e do time, para o que é lido
// sem conta nenhuma.
func (a *Accounts) CheckShared(ctx context.Context, teamID, repoURL string) error {
	return a.checkRules(ctx, RepoUse{TeamID: teamID, RepoURL: repoURL}, nil)
}

// Refusals é CheckRepo para uma lista: o motivo de cada recusa, ou vazio.
// Enquanto as contas antigas de alguém são importadas, não há recusa conhecida.
func (a *Accounts) Refusals(ctx context.Context, uses []RepoUse) ([]string, error) {
	once := a.once()
	out := make([]string, len(uses))
	for i, use := range uses {
		if use.RepoURL == "" {
			continue
		}
		err := once.CheckRepo(ctx, use)
		switch {
		case RepoDenied(err):
			out[i] = err.Error()
		case err != nil && !errors.Is(err, ErrSecretsUnavailable):
			return nil, err
		}
	}
	return out, nil
}

// once é a mesma escolha, que lê uma vez só o que se repete.
func (a *Accounts) once() *Accounts {
	once := *a
	once.store = &readOnce{AccountStore: a.store, teams: map[string]RepoRule{}, conns: map[string][]Connection{}, ofTeam: map[string][]Connection{}, users: map[string]User{}}
	return &once
}

// readOnce lê uma vez só o que se repete numa lista de recursos.
type readOnce struct {
	AccountStore
	org     *RepoRule
	teams   map[string]RepoRule
	conns   map[string][]Connection
	ofTeam  map[string][]Connection
	users   map[string]User
	pending []string
}

func (r *readOnce) OrganizationRepos(ctx context.Context) (RepoRule, error) {
	if r.org == nil {
		rule, err := r.AccountStore.OrganizationRepos(ctx)
		if err != nil {
			return RepoRule{}, err
		}
		r.org = &rule
	}
	return *r.org, nil
}

func (r *readOnce) TeamRepos(ctx context.Context, id string) (RepoRule, error) {
	return remember(r.teams, id, func() (RepoRule, error) { return r.AccountStore.TeamRepos(ctx, id) })
}

func (r *readOnce) ListConnections(ctx context.Context, ownerID string) ([]Connection, error) {
	return remember(r.conns, ownerID, func() ([]Connection, error) { return r.AccountStore.ListConnections(ctx, ownerID) })
}

func (r *readOnce) TeamConnections(ctx context.Context, teamID string) ([]Connection, error) {
	return remember(r.ofTeam, teamID, func() ([]Connection, error) { return r.AccountStore.TeamConnections(ctx, teamID) })
}

func (r *readOnce) GetUser(ctx context.Context, id string) (User, error) {
	return remember(r.users, id, func() (User, error) { return r.AccountStore.GetUser(ctx, id) })
}

func (r *readOnce) PendingImports(ctx context.Context) ([]string, error) {
	var err error
	if r.pending == nil {
		r.pending, err = r.AccountStore.PendingImports(ctx)
	}
	return r.pending, err
}

func remember[T any](known map[string]T, key string, read func() (T, error)) (T, error) {
	if v, ok := known[key]; ok {
		return v, nil
	}
	v, err := read()
	if err == nil {
		known[key] = v
	}
	return v, err
}

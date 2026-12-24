// Package mcpservers cadastra os servidores MCP da organização, dos times e das pessoas, e
// leva a eles os pedidos dos agentes. A credencial é acrescentada aqui, e nunca chega à
// sandbox (ADR 0051).
package mcpservers

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"

	"golang.org/x/net/http/httpguts"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/network"
	"remote-agents/internal/controlplane/secrets"
	"remote-agents/internal/ids"
)

// Store é o que o serviço guarda e consulta.
type Store interface {
	cp.MCPServerStore
	cp.MCPLoginStore
	cp.ProfilePolicies
	GetUser(ctx context.Context, id string) (cp.User, error)
	ListUsers(ctx context.Context) ([]cp.User, error)
}

// Vault guarda o valor dos cabeçalhos, o cadastro nos servidores de login e os tokens das
// pessoas.
type Vault interface {
	MCPHeaders(ctx context.Context, s cp.MCPServer) (map[string]string, bool, error)
	SetMCPHeaders(ctx context.Context, s cp.MCPServer, values map[string]string) error
	DeleteMCPHeaders(ctx context.Context, id string) error
	MCPApp(ctx context.Context, s cp.MCPServer) (cp.MCPApp, error)
	SetMCPApp(ctx context.Context, s cp.MCPServer, app cp.MCPApp) error
	DeleteMCPApp(ctx context.Context, serverID string) error
	MCPGrant(ctx context.Context, l cp.MCPLogin) (cp.MCPGrant, error)
	SetMCPGrant(ctx context.Context, l cp.MCPLogin, g cp.MCPGrant) error
	DeleteMCPGrant(ctx context.Context, loginID string) error
}

// Sandboxes é o que o serviço usa do ciclo de vida das sandboxes.
type Sandboxes interface {
	cp.Auditor
	StartingSandbox(ctx context.Context, id string) (cp.Sandbox, cp.User, error)
	Unattended(ctx context.Context, sb cp.Sandbox, session string) bool
	Notify(userID, text string)
	// DriverNames são as outras pessoas que já conduziram a sandbox.
	DriverNames(ctx context.Context, sandboxID string) []string
	// Lent diz se alguém além do dono conduz ou já conduziu a sandbox; na dúvida, sim.
	Lent(ctx context.Context, sb cp.Sandbox) bool
	PolicyFor(ctx context.Context, teamID string) (cp.Policy, error)
}

// Networks diz a que destinos uma sandbox chega.
type Networks interface {
	SandboxHosts(ctx context.Context, sb cp.Sandbox) ([]string, error)
	TargetHosts(ctx context.Context, of cp.NetworkTarget) ([]string, error)
}

// Service cadastra os servidores e atende os agentes. Nenhum método devolve o valor de um
// cabeçalho.
type Service struct {
	store     Store
	vault     Vault
	sandboxes Sandboxes
	networks  Networks
	client    *Client
	locks     sync.Map // por perfil ou servidor: uma mudança de cada vez, no banco e no cofre
	busy      counter
	refusals  refusals
	logins    *logins
	log       *slog.Logger
}

// New cria o serviço.
func New(store Store, vault Vault, sandboxes Sandboxes, networks Networks, client *Client, log *slog.Logger) *Service {
	return &Service{store: store, vault: vault, sandboxes: sandboxes, networks: networks, client: client, logins: newLogins(), log: log}
}

// warn registra uma falha do cofre ou da rede: quem usa só lê um motivo fixo, e quem opera a
// plataforma precisa do erro. Os cabeçalhos não passam por aqui.
func (s *Service) warn(ctx context.Context, srv cp.MCPServer, err error) {
	if err != nil {
		s.log.WarnContext(ctx, "falha num servidor MCP", "servidor", srv.ID, "erro", err)
	}
}

func (s *Service) vaultDown(ctx context.Context, srv cp.MCPServer, err error) error {
	s.warn(ctx, srv, err)
	return fmt.Errorf("%w: %w", cp.ErrSecretsUnavailable, err)
}

// failed registra o erro da conexão, se foi ela que falhou.
func (s *Service) failed(ctx context.Context, srv cp.MCPServer, err error) {
	var f *Failure
	if errors.As(err, &f) {
		s.warn(ctx, srv, f.cause)
	}
}

func (s *Service) lock(key string) (unlock func()) {
	v, _ := s.locks.LoadOrStore(key, &sync.Mutex{})
	mu := v.(*sync.Mutex)
	mu.Lock()
	return mu.Unlock
}

// Header é um cabeçalho que a plataforma acrescenta. Sem valor, fica o que já estava no
// cofre.
type Header struct {
	Name  string `json:"name"`
	Value string `json:"value,omitempty"`
}

// Request é um servidor como a pessoa o escreve.
type Request struct {
	Name        string   `json:"name"`
	Description string   `json:"description"`
	URL         string   `json:"url"`
	Headers     []Header `json:"headers"`
	// Auth é headers ou oauth. Sem ele, um servidor novo é headers, e um que existe fica como está.
	Auth string `json:"auth,omitempty"`
	// Scopes são as permissões a pedir no login; vazia, as que o servidor disser. Sem ela, ficam
	// as que já estavam.
	Scopes []string `json:"scopes,omitempty"`
	// ClientID e ClientSecret são os da plataforma no servidor de login, se ele não a cadastra
	// sozinho. Sem um deles, fica o que já estava; um client vazio o tira.
	ClientID     *string  `json:"clientId,omitempty"`
	ClientSecret string   `json:"clientSecret,omitempty"`
	Tools        []string `json:"tools"`
	Enabled      bool     `json:"enabled"`
	Unattended   bool     `json:"unattended"`
}

// Change é um servidor mudado a partir da versão que a pessoa leu.
type Change struct {
	Request
	Version int `json:"version"`
}

// Por que um servidor ligado não chega às sandboxes.
const (
	BlockedPolicy  = "policy"  // as regras não aceitam servidores pessoais
	BlockedNetwork = "network" // o destino não está liberado na rede
	BlockedSecret  = "secret"  // faltam os cabeçalhos no cofre
	BlockedName    = "name"    // a organização tem um ligado com este nome
	BlockedTeam    = "team"    // um time da pessoa tem: nas sandboxes dele, vale o do time
	BlockedLogins  = "logins"  // as regras não aceitam o login de cada pessoa
	BlockedIssuer  = "issuer"  // falta aprovar o servidor de login
)

// Item é um servidor na lista.
type Item struct {
	cp.MCPServer
	// SavedBy é o nome de quem o salvou. Só quem cuida dele o recebe.
	SavedBy string `json:"savedBy,omitempty"`
	Blocked string `json:"blocked,omitempty"`
	// Login é a conexão de quem pede, num servidor com o login de cada pessoa.
	Login *LoginView `json:"login,omitempty"`
	// CallbackURL é o endereço de retorno a cadastrar num client informado à mão. Só vai a quem
	// cuida do servidor.
	CallbackURL string `json:"callbackUrl,omitempty"`
}

// List são os servidores de um perfil.
type List struct {
	Items   []Item `json:"items"`
	CanEdit bool   `json:"canEdit"`
	// CanDelete vale também para quem deixou de operar agentes, nos próprios.
	CanDelete bool `json:"canDelete"`
	Limit     int  `json:"limit"`
	// Allowed é falso no perfil pessoal se as regras não aceitam servidores pessoais.
	Allowed bool `json:"allowed"`
	// Logins diz se as regras aceitam servidores com o login de cada pessoa.
	Logins bool `json:"logins"`
}

func canManage(user cp.User, ref cp.ProfileRef) error {
	return cp.Authorize(user, ref.ManageMCP(), ref.Resource())
}

// List devolve os servidores do perfil a quem pode lê-lo.
func (s *Service) List(ctx context.Context, user cp.User, ref cp.ProfileRef) (List, error) {
	if err := cp.Authorize(user, ref.Action(cp.ReadProfile), ref.Resource()); err != nil {
		return List{}, err
	}
	policy, err := cp.EffectiveProfilePolicy(ctx, s.store, ref.TeamID)
	if err != nil {
		return List{}, err
	}
	servers, err := s.store.MCPServers(ctx, []cp.ProfileRef{ref})
	if err != nil {
		return List{}, err
	}
	hosts, err := s.networks.TargetHosts(ctx, cp.NetworkTarget{TeamID: ref.TeamID})
	// Logo que a plataforma inicia, a rede ainda não é conhecida: a lista aparece sem dizer
	// nada sobre ela.
	unknown := errors.Is(err, network.ErrNotReady)
	if err != nil && !unknown {
		return List{}, err
	}
	above, err := s.above(ctx, user, ref)
	if err != nil {
		return List{}, err
	}
	out := List{
		Items: make([]Item, len(servers)), CanEdit: canManage(user, ref) == nil, CanDelete: cp.Can(user, ref.DeleteMCP(), ref.Resource()),
		Limit: policy.MaxMCPServers, Allowed: ref.Level != cp.ProfilePerson || policy.PersonalMCP,
		Logins: policy.MCPLogins,
	}
	for i, srv := range servers {
		item := Item{MCPServer: srv}
		switch {
		case !out.Allowed:
			item.Blocked = BlockedPolicy
		case !srv.Ready:
			item.Blocked = BlockedSecret
		case srv.Auth == cp.MCPOAuth && !policy.MCPLogins:
			item.Blocked = BlockedLogins
		case !unknown && !cp.HostWithin(hosts, srv.Host()):
			item.Blocked = BlockedNetwork
		case srv.Auth == cp.MCPOAuth && srv.Issuer == "":
			item.Blocked = BlockedIssuer
		default:
			item.Blocked = above[srv.Name]
		}
		if out.CanEdit {
			u, err := s.store.GetUser(ctx, srv.SavedBy)
			if err != nil && !errors.Is(err, cp.ErrNotFound) {
				return List{}, err
			}
			item.SavedBy = u.Name
		}
		if srv.Auth == cp.MCPOAuth {
			if item.Login, err = s.loginView(ctx, user, srv); err != nil {
				return List{}, err
			}
			if out.CanEdit {
				item.CallbackURL = s.logins.callback(srv.ID)
			}
		}
		out.Items[i] = item
	}
	return out, nil
}

// above são os nomes que um nível de cima já usa, e por isso não chegam deste.
func (s *Service) above(ctx context.Context, user cp.User, ref cp.ProfileRef) (map[string]string, error) {
	out := map[string]string{}
	take := func(ref cp.ProfileRef, why string) error {
		servers, err := s.store.MCPServers(ctx, []cp.ProfileRef{ref})
		for _, srv := range servers {
			if srv.Enabled && out[srv.Name] == "" {
				out[srv.Name] = why
			}
		}
		return err
	}
	if ref.Level == cp.ProfileOrg {
		return out, nil
	}
	if err := take(cp.ProfileRef{Level: cp.ProfileOrg}, BlockedName); err != nil {
		return nil, err
	}
	if ref.Level == cp.ProfilePerson {
		for _, t := range user.Teams {
			if err := take(cp.ProfileRef{Level: cp.ProfileTeam, TeamID: t.TeamID}, BlockedTeam); err != nil {
				return nil, err
			}
		}
	}
	return out, nil
}

// Unreachable são os servidores cujo destino a rede de uma sandbox nova não alcança.
func (s *Service) Unreachable(ctx context.Context, of cp.NetworkTarget, servers []cp.MCPServer) ([]string, error) {
	hosts, err := s.networks.TargetHosts(ctx, of)
	if errors.Is(err, network.ErrNotReady) {
		return nil, nil
	}
	var out []string
	for _, srv := range servers {
		if err == nil && !cp.HostWithin(hosts, srv.Host()) {
			out = append(out, srv.ID)
		}
	}
	return out, err
}

// fill confere o pedido e o leva para srv. fresh são os valores que vieram nele.
func fill(srv cp.MCPServer, req Request) (out cp.MCPServer, fresh map[string]string, err error) {
	srv.Name, srv.Description, srv.URL = strings.TrimSpace(req.Name), strings.TrimSpace(req.Description), strings.TrimSpace(req.URL)
	srv.Tools, srv.Enabled, srv.Unattended = slices.Compact(slices.Sorted(slices.Values(req.Tools))), req.Enabled, req.Unattended
	srv.Headers, fresh = []string{}, map[string]string{}
	for _, h := range req.Headers {
		if h.Value != "" {
			if len(h.Value) > secrets.MaxValueSize || !httpguts.ValidHeaderFieldValue(h.Value) {
				return srv, nil, fmt.Errorf("%w: o valor do cabeçalho %q tem quebra de linha ou passa de %d KB", cp.ErrInvalidInput, h.Name, secrets.MaxValueSize>>10)
			}
			fresh[h.Name] = strings.TrimSpace(h.Value)
		}
		srv.Headers = append(srv.Headers, h.Name)
	}
	srv.Auth = cmp.Or(req.Auth, srv.Auth, cp.MCPHeaders)
	if srv.Auth != cp.MCPOAuth { // o que ficou de quando pedia o login não segue
		srv.ClientID, srv.Scopes = "", nil
	}
	if req.ClientID != nil {
		srv.ClientID = strings.TrimSpace(*req.ClientID)
	}
	if req.Scopes != nil || srv.Scopes == nil {
		srv.Scopes = []string{}
		for _, scope := range req.Scopes {
			srv.Scopes = append(srv.Scopes, strings.TrimSpace(scope))
		}
	}
	if req.ClientSecret != "" && (srv.ClientID == "" || len(req.ClientSecret) > secrets.MaxValueSize || !httpguts.ValidHeaderFieldValue(req.ClientSecret)) {
		return srv, nil, fmt.Errorf("%w: o segredo do client precisa de um client, e não pode ter quebra de linha nem passar de %d KB", cp.ErrInvalidInput, secrets.MaxValueSize>>10)
	}
	return srv, fresh, srv.Check()
}

// Create cadastra um servidor.
func (s *Service) Create(ctx context.Context, user cp.User, ref cp.ProfileRef, req Request) (cp.MCPServer, error) {
	if err := canManage(user, ref); err != nil {
		return cp.MCPServer{}, err
	}
	srv, values, err := fill(cp.MCPServer{ID: ids.New("mcp-"), ProfileRef: ref, SavedBy: user.ID}, req)
	if err != nil {
		return cp.MCPServer{}, err
	}
	if err := complete(srv, values); err != nil {
		return cp.MCPServer{}, err
	}
	srv.HasSecret = req.ClientSecret != ""
	policy, err := s.policyFor(ctx, ref)
	if err == nil {
		err = acceptLogin(policy, srv)
	}
	if err != nil {
		return cp.MCPServer{}, err
	}
	defer s.lock(srv.Holder())()
	// O registro antes: um valor que ele não aponta não seria achado para apagar.
	if err := s.store.CreateMCPServer(ctx, srv, policy.MaxMCPServers); err != nil {
		return cp.MCPServer{}, taken(err, srv)
	}
	err = s.keepApp(ctx, srv, req.ClientSecret, true)
	if err == nil {
		err = s.keep(ctx, srv, values)
	}
	if err != nil {
		// O cofre pode ter gravado e só a resposta se perdido.
		return cp.MCPServer{}, errors.Join(err, s.drop(context.WithoutCancel(ctx), user, srv))
	}
	s.audit(ctx, user, "create", srv)
	return s.store.GetMCPServer(ctx, srv.ID)
}

// policyFor são as regras do perfil, com a recusa do pessoal onde ele não vale.
func (s *Service) policyFor(ctx context.Context, ref cp.ProfileRef) (cp.ProfilePolicy, error) {
	policy, err := cp.EffectiveProfilePolicy(ctx, s.store, ref.TeamID)
	if err == nil && ref.Level == cp.ProfilePerson && !policy.PersonalMCP {
		err = fmt.Errorf("%w: a organização não aceita servidores MCP pessoais", cp.ErrConflict)
	}
	return policy, err
}

// acceptLogin recusa o servidor com o login de cada pessoa onde as regras não o aceitam.
func acceptLogin(policy cp.ProfilePolicy, srv cp.MCPServer) error {
	if srv.Auth == cp.MCPOAuth && !policy.MCPLogins {
		return fmt.Errorf("%w: as regras não aceitam servidores MCP com o login de cada pessoa", cp.ErrConflict)
	}
	return nil
}

func taken(err error, srv cp.MCPServer) error {
	if errors.Is(err, cp.ErrConflict) && !errors.Is(err, cp.ErrMCPLimit) {
		return fmt.Errorf("%w: este perfil já tem um servidor chamado %s", cp.ErrConflict, srv.Name)
	}
	return err
}

// complete confere que todo cabeçalho tem um valor.
func complete(srv cp.MCPServer, values map[string]string) error {
	for _, name := range srv.Headers {
		if values[name] == "" {
			return fmt.Errorf("%w: informe o valor do cabeçalho %q", cp.ErrInvalidInput, name)
		}
	}
	return nil
}

// keep guarda os cabeçalhos no cofre e só então deixa o servidor chegar às sandboxes.
func (s *Service) keep(ctx context.Context, srv cp.MCPServer, values map[string]string) error {
	if err := s.vault.SetMCPHeaders(ctx, srv, values); err != nil {
		return s.vaultDown(ctx, srv, err)
	}
	return s.store.ReadyMCPServer(ctx, srv.ID)
}

// mine devolve o servidor a quem cuida dele. Para quem nem o vê, ele não existe.
func (s *Service) mine(ctx context.Context, user cp.User, id string) (cp.MCPServer, error) {
	return s.find(ctx, user, id, cp.ProfileRef.ManageMCP)
}

func (s *Service) find(ctx context.Context, user cp.User, id string, action func(cp.ProfileRef) cp.Action) (cp.MCPServer, error) {
	srv, err := s.store.GetMCPServer(ctx, id)
	if err == nil {
		err = cp.Authorize(user, srv.Action(cp.ReadProfile), srv.Resource())
	}
	if err == nil {
		err = cp.Authorize(user, action(srv.ProfileRef), srv.Resource())
	}
	if err != nil {
		return cp.MCPServer{}, err
	}
	return srv, nil
}

// Update troca o servidor. Os cabeçalhos sem valor ficam como estavam, desde que o endereço
// continue no mesmo servidor: quem o muda para outro não leva a credencial junto.
func (s *Service) Update(ctx context.Context, user cp.User, id string, req Change) (cp.MCPServer, error) {
	found, err := s.mine(ctx, user, id)
	if err != nil {
		return cp.MCPServer{}, err
	}
	defer s.lock(found.Holder())()
	defer s.lock(id)()
	old, err := s.store.GetMCPServer(ctx, id)
	if err != nil {
		return cp.MCPServer{}, err
	}
	if req.Version < 1 {
		return cp.MCPServer{}, fmt.Errorf("%w: informe em version a versão do servidor que você leu", cp.ErrInvalidInput)
	}
	if req.Version != old.Version {
		return cp.MCPServer{}, fmt.Errorf("%w: alguém mudou este servidor enquanto isso; veja como ele está e mude de novo", cp.ErrConflict)
	}
	srv, values, err := fill(old, req.Request)
	if err != nil {
		return cp.MCPServer{}, err
	}
	// Desligar, ou tirar das tarefas, vale mesmo onde a regra não aceita mais o servidor.
	if srv.Enabled {
		policy, err := s.policyFor(ctx, srv.ProfileRef)
		if err == nil {
			err = acceptLogin(policy, srv)
		}
		if err != nil {
			return cp.MCPServer{}, err
		}
	}
	if srv.Origin() == old.Origin() {
		if err := s.reuse(ctx, old, srv, values); err != nil {
			return cp.MCPServer{}, err
		}
	}
	if err := complete(srv, values); err != nil {
		return cp.MCPServer{}, err
	}
	if srv.URL != old.URL {
		srv.Seen, srv.Changed, srv.Noticed = nil, nil, false // é outro servidor: o que se conferiu não vale
	}
	// Para outro endereço, ou outro client, o login aprovado e as conexões não valem.
	another := srv.URL != old.URL || srv.Auth != old.Auth || srv.ClientID != old.ClientID
	if another {
		srv.Issuer, srv.LoginHost, srv.LoginResource = "", "", ""
	}
	if err := s.checkSecret(ctx, old, &srv, req.ClientSecret, another); err != nil {
		return cp.MCPServer{}, err
	}
	srv.Ready, srv.SavedBy = false, user.ID
	if err := s.store.UpdateMCPServer(ctx, srv); err != nil {
		return cp.MCPServer{}, taken(err, srv)
	}
	if another {
		why := droppedChanged
		if srv.Auth != cp.MCPOAuth {
			why = droppedHeaders
		}
		if err := s.dropLogins(ctx, user, old, why); err != nil {
			return cp.MCPServer{}, err
		}
	}
	if err := s.keepApp(ctx, srv, req.ClientSecret, another || !old.Ready); err != nil {
		return cp.MCPServer{}, err
	}
	if err := s.keep(ctx, srv, values); err != nil {
		return cp.MCPServer{}, err
	}
	s.audit(ctx, user, "update", srv)
	return s.store.GetMCPServer(ctx, id)
}

// reuse completa values com os cabeçalhos do cofre que o pedido não trocou.
func (s *Service) reuse(ctx context.Context, old, srv cp.MCPServer, values map[string]string) error {
	if !slices.ContainsFunc(srv.Headers, func(name string) bool { return values[name] == "" }) {
		return nil
	}
	kept, _, err := s.vault.MCPHeaders(ctx, old)
	if err != nil {
		return s.vaultDown(ctx, srv, err)
	}
	for _, name := range srv.Headers {
		if values[name] == "" && kept[name] != "" {
			values[name] = kept[name]
		}
	}
	return nil
}

// Delete apaga o servidor e os cabeçalhos dele. As sandboxes deixam de alcançá-lo na hora. Quem
// deixou de operar agentes ainda apaga a credencial que deixou.
func (s *Service) Delete(ctx context.Context, user cp.User, id string) error {
	srv, err := s.find(ctx, user, id, cp.ProfileRef.DeleteMCP)
	if err != nil {
		return err
	}
	defer s.lock(srv.Holder())()
	defer s.lock(id)()
	if err := s.drop(ctx, user, srv); err != nil {
		return err
	}
	s.audit(ctx, user, "delete", srv)
	return nil
}

// drop apaga os cabeçalhos e, sem eles, o registro. Se o cofre não responde, o registro
// fica, sem chegar a ninguém, para alguém poder apagar de novo.
func (s *Service) drop(ctx context.Context, user cp.User, srv cp.MCPServer) error {
	if err := s.empty(ctx, user, srv); err != nil {
		return err
	}
	return s.store.DeleteMCPServer(ctx, srv.ID)
}

func (s *Service) empty(ctx context.Context, user cp.User, srv cp.MCPServer) error {
	now, err := s.store.GetMCPServer(ctx, srv.ID)
	if err != nil {
		return err
	}
	now.Ready = false
	if err := s.store.UpdateMCPServer(ctx, now); err != nil {
		return err
	}
	if err := s.dropLogins(ctx, user, now, droppedGone); err != nil {
		return err
	}
	if err := s.vault.DeleteMCPApp(ctx, srv.ID); err != nil {
		return s.vaultDown(ctx, srv, err)
	}
	if err := s.vault.DeleteMCPHeaders(ctx, srv.ID); err != nil {
		return s.vaultDown(ctx, srv, err)
	}
	return nil
}

// DropTeam apaga os cabeçalhos dos servidores do time e, com nenhum a mais podendo entrar,
// chama then, que apaga o time e os registros. Se o cofre falha, o time fica.
func (s *Service) DropTeam(ctx context.Context, teamID string, then func() error) error {
	ref := cp.ProfileRef{Level: cp.ProfileTeam, TeamID: teamID}
	defer s.lock(cp.MCPServer{ProfileRef: ref}.Holder())()
	servers, err := s.store.MCPServers(ctx, []cp.ProfileRef{ref})
	if err != nil {
		return err
	}
	for _, srv := range servers {
		leave := s.lock(srv.ID)
		err := s.empty(ctx, cp.Platform, srv)
		leave()
		if err != nil {
			return err
		}
	}
	return then()
}

// actions é o começo do nome das ações de um nível na auditoria. As pessoais têm as suas, cujo
// detalhe só a pessoa lê.
func actions(level cp.ProfileLevel) string {
	if level == cp.ProfilePerson {
		return "mcp.personal_"
	}
	return "mcp."
}

// audit registra a mudança com o destino e os nomes, nunca com um valor.
func (s *Service) audit(ctx context.Context, user cp.User, verb string, srv cp.MCPServer) {
	tools := "todas as ferramentas"
	if len(srv.Tools) > 0 {
		tools = fmt.Sprintf("%d ferramentas", len(srv.Tools))
	}
	s.record(ctx, user, verb, srv, fmt.Sprintf("%s, credencial=%s, cabeçalhos: %d, %s, ligado=%t, tarefas=%t", srv.Origin(), srv.Auth, len(srv.Headers), tools, srv.Enabled, srv.Unattended))
}

func (s *Service) record(ctx context.Context, user cp.User, verb string, srv cp.MCPServer, extra string) {
	level := string(srv.Level)
	if srv.Level == cp.ProfileTeam {
		level += "=" + srv.TeamID
	}
	// A mudança já foi feita: o registro fica mesmo que a pessoa feche a aba.
	s.sandboxes.Audit(context.WithoutCancel(ctx), user, actions(srv.Level)+verb, srv.ID, level+", servidor "+srv.Name+": "+extra)
}

// ForSandbox são os servidores que a sandbox recebe agora: os da organização, os do time
// enquanto o dono é dele e os da pessoa. De um mesmo nome fica o do nível de cima. A de
// teste e a de um revisor não recebem nenhum.
func (s *Service) ForSandbox(ctx context.Context, sb cp.Sandbox, owner cp.User) ([]cp.MCPServer, error) {
	out := []cp.MCPServer{}
	if sb.Locked() {
		return out, nil
	}
	refs, teamID := []cp.ProfileRef{{Level: cp.ProfileOrg}}, ""
	if sb.TeamID != "" && cp.Can(owner, cp.ShareWithTeam, cp.Resource{TeamID: sb.TeamID}) {
		teamID = sb.TeamID
		refs = append(refs, cp.ProfileRef{Level: cp.ProfileTeam, TeamID: teamID})
	}
	policy, err := cp.EffectiveProfilePolicy(ctx, s.store, teamID)
	if err != nil {
		return nil, err
	}
	if policy.PersonalMCP {
		refs = append(refs, cp.ProfileRef{Level: cp.ProfilePerson, OwnerID: owner.ID})
	}
	servers, err := s.store.MCPServers(ctx, refs)
	if err != nil {
		return nil, err
	}
	alone, names := sb.OriginTask != "" || sb.Pool != "", map[string]bool{}
	for _, srv := range servers {
		if !srv.Enabled || names[srv.Name] {
			continue
		}
		// O nome é do nível de cima mesmo que ele não chegue agora: outro não toma o lugar dele.
		names[srv.Name] = true
		if srv.Auth == cp.MCPOAuth && (!policy.MCPLogins || srv.Issuer == "") {
			continue
		}
		if srv.Ready && (!alone || srv.Unattended) {
			out = append(out, srv)
		}
	}
	return out, nil
}

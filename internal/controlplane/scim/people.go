package scim

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"strconv"
	"strings"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/ids"
)

const (
	// maxPage é o maior número de pessoas numa resposta, e o de quem não diz quantas quer.
	maxPage = 100
	// maxFilter é o maior filtro lido.
	maxFilter = 1000
)

// idForm é a forma dos identificadores daqui: outra coisa não existe, e não chega ao banco.
var idForm = regexp.MustCompile(`^[A-Za-z0-9-]{1,64}$`)

// Query é o que o provedor pede numa busca, como veio.
type Query struct{ Filter, StartIndex, Count string }

// onlyEquals é o filtro que os provedores usam para achar quem já mandaram.
var onlyEquals = regexp.MustCompile(`^\s*([A-Za-z0-9:.]+)\s+(?i:eq)\s+("(?:[^"\\]|\\.)*")\s*$`)

// searched é por onde se acha cada recurso.
type searched struct {
	schema, example string
	fields          []cp.DirectoryField
}

var (
	people = searched{userSchema, `userName, externalId e id, como userName eq "ana@example.com"`, []cp.DirectoryField{cp.DirectoryByUserName, cp.DirectoryByExternalID, cp.DirectoryByID}}
	groups = searched{groupSchema, `displayName, externalId e id, como displayName eq "Engenharia"`, []cp.DirectoryField{cp.DirectoryByName, cp.DirectoryByExternalID, cp.DirectoryByID}}
)

func parseFilter(filter string, in searched) (cp.DirectoryQuery, error) {
	if strings.TrimSpace(filter) == "" {
		return cp.DirectoryQuery{}, nil
	}
	refused := bad(invalidFilter, "só há o filtro de igualdade em %s", in.example)
	m := onlyEquals.FindStringSubmatch(filter)
	var value string
	if len(filter) > maxFilter || m == nil || json.Unmarshal([]byte(m[2]), &value) != nil || strings.ContainsRune(value, 0) {
		return cp.DirectoryQuery{}, refused
	}
	name := strings.TrimPrefix(strings.ToLower(m[1]), strings.ToLower(in.schema)+":")
	for _, field := range in.fields {
		if name == strings.ToLower(string(field)) {
			return cp.DirectoryQuery{Field: field, Value: value}, nil
		}
	}
	return cp.DirectoryQuery{}, refused
}

// number lê um número da busca; vazio é standard.
func number(name, text string, standard int) (int, error) {
	if text == "" {
		return standard, nil
	}
	n, err := strconv.Atoi(text)
	if err != nil {
		return 0, bad(invalidValue, "%s é um número", name)
	}
	return n, nil
}

// parseQuery lê uma busca. start é a posição da primeira da resposta.
func (s *Service) parseQuery(ctx context.Context, c Caller, q Query, in searched) (find cp.DirectoryQuery, start int, err error) {
	if find, err = parseFilter(q.Filter, in); err != nil {
		return find, 0, s.note(ctx, c, err)
	}
	if start, err = number("startIndex", q.StartIndex, 1); err != nil {
		return find, 0, err
	}
	count, err := number("count", q.Count, maxPage)
	start = max(start, 1) // o padrão manda ler assim o que é menor
	find.Offset, find.Limit = start-1, min(max(count, 0), maxPage)
	return find, start, err
}

// Find busca pessoas. base é o endereço do SCIM, para os endereços delas.
func (s *Service) Find(ctx context.Context, c Caller, q Query, base string) (List, error) {
	find, start, err := s.parseQuery(ctx, c, q, people)
	if err != nil {
		return List{}, err
	}
	list, total, err := s.store.FindDirectoryUsers(ctx, c.provider, find)
	if err != nil {
		return List{}, err
	}
	out := make([]User, len(list))
	for i, u := range list {
		out[i] = c.user(u, base)
	}
	return listOf(out, total, start), nil
}

// Get devolve uma pessoa.
func (s *Service) Get(ctx context.Context, c Caller, id, base string) (User, error) {
	if !idForm.MatchString(id) {
		return User{}, cp.ErrNotFound
	}
	list, _, err := s.store.FindDirectoryUsers(ctx, c.provider, cp.DirectoryQuery{Field: cp.DirectoryByID, Value: id, Limit: 1})
	if err != nil {
		return User{}, err
	}
	if len(list) == 0 {
		return User{}, cp.ErrNotFound
	}
	return c.user(list[0], base), nil
}

// Create guarda uma pessoa que o provedor mandou. Ela só ganha conta quando entra.
func (s *Service) Create(ctx context.Context, c Caller, raw []byte, base string) (User, error) {
	body, err := parseUser(raw)
	if err != nil {
		return User{}, s.note(ctx, c, err)
	}
	u := cp.DirectoryUser{ID: ids.New("scu-"), Provider: c.provider, Active: true, CreatedAt: s.now().UTC()}
	if err := errors.Join(body.put(&u), check(u)); err != nil {
		return User{}, s.note(ctx, c, err)
	}
	_, total, err := s.store.FindDirectoryUsers(ctx, c.provider, cp.DirectoryQuery{})
	if err != nil {
		return User{}, err
	}
	if total >= maxPeople {
		return User{}, s.note(ctx, c, &Error{Status: 403, Detail: "o provedor já mandou o máximo de pessoas"})
	}
	out, err := s.store.CreateDirectoryUser(ctx, u)
	if err != nil {
		return User{}, s.failed(ctx, c, u.ID, u.UserName, err)
	}
	s.platform.Audit(context.WithoutCancel(ctx), author(c.name), "directory.user_create", out.User.ID, u.UserName)
	s.settled(ctx, c.name, out)
	s.follow(ctx, c.provider, out.User.AccountID)
	return c.user(out.User, base), nil
}

// Replace troca uma pessoa inteira.
func (s *Service) Replace(ctx context.Context, c Caller, id string, raw []byte, base string) (User, error) {
	body, err := parseUser(raw)
	if err != nil {
		return User{}, s.note(ctx, c, err)
	}
	return s.change(ctx, c, id, base, body.put)
}

// Patch muda parte de uma pessoa.
func (s *Service) Patch(ctx context.Context, c Caller, id string, raw []byte, base string) (User, error) {
	ops, err := parsePatch(raw, maxOperations)
	if err != nil {
		return User{}, s.note(ctx, c, err)
	}
	return s.change(ctx, c, id, base, func(u *cp.DirectoryUser) error { return patch(u, ops) })
}

// Delete apaga uma pessoa e desliga a conta dela. Os recursos ficam.
func (s *Service) Delete(ctx context.Context, c Caller, id string) error {
	if !idForm.MatchString(id) {
		return cp.ErrNotFound
	}
	at := s.now().UTC()
	name := ""
	out, err := s.store.ChangeDirectoryUser(ctx, c.provider, id, at, func(u *cp.DirectoryUser) error {
		name = u.UserName
		// Fica só o que recusa um login dela.
		u.Active, u.Restored, u.UserName, u.Profile, u.DeletedAt = false, false, "", cp.DirectoryProfile{}, &at
		return nil
	})
	if err != nil {
		return s.failed(ctx, c, id, name, err)
	}
	s.platform.Audit(context.WithoutCancel(ctx), author(c.name), "directory.user_delete", id, name)
	s.settled(ctx, c.name, out)
	return nil
}

func (s *Service) change(ctx context.Context, c Caller, id, base string, change func(*cp.DirectoryUser) error) (User, error) {
	if !idForm.MatchString(id) {
		return User{}, cp.ErrNotFound
	}
	name := ""
	out, err := s.store.ChangeDirectoryUser(ctx, c.provider, id, s.now().UTC(), func(u *cp.DirectoryUser) error {
		name = u.UserName
		if err := change(u); err != nil {
			return err
		}
		return check(*u)
	})
	if err != nil {
		return User{}, s.failed(ctx, c, id, name, err)
	}
	if changed(out.Before, out.User) {
		s.platform.Audit(context.WithoutCancel(ctx), author(c.name), "directory.user_update", id, out.User.UserName)
	}
	s.settled(ctx, c.name, out)
	s.follow(ctx, c.provider, out.User.AccountID)
	return c.user(out.User, base), nil
}

// changed diz se o que o provedor mandou é diferente do que havia: ele reenvia todos.
func changed(a, b cp.DirectoryUser) bool {
	return a.UserName != b.UserName || a.ExternalID != b.ExternalID || a.Profile != b.Profile || a.Active != b.Active
}

// failed anota a recusa de uma mudança. O freio e o último administrador pedem alguém.
func (s *Service) failed(ctx context.Context, c Caller, id, who string, err error) error {
	switch {
	case errors.Is(err, cp.ErrDirectoryBrake):
		s.refused(ctx, c.provider, "brake", id, "o freio segurou o desligamento de "+who+": já foram muitos na última hora. Se estiver certo, aumente o limite")
	case errors.Is(err, cp.ErrLastAdmin):
		s.refused(ctx, c.provider, "last_admin", id, "o provedor quis desligar "+who+", que é o último administrador com acesso")
	default:
		return s.note(ctx, c, err)
	}
	return err
}

// note guarda, para a tela, o pedido que o provedor precisa corrigir. O que é rotina, como
// procurar quem não existe, fica de fora.
func (s *Service) note(ctx context.Context, c Caller, err error) error {
	if e := AsError(err); e != nil && e.Status != 404 && e.Type != uniqueness {
		s.problem(ctx, c.provider, e.Detail)
	}
	return err
}

// --- o que o serviço faz

type supported struct {
	Supported bool `json:"supported"`
}

// Config é o ServiceProviderConfig.
func Config(base string) any {
	return map[string]any{
		"schemas": []string{"urn:ietf:params:scim:schemas:core:2.0:ServiceProviderConfig"},
		"patch":   supported{true}, "changePassword": supported{}, "sort": supported{}, "etag": supported{},
		"bulk":   map[string]any{"supported": false, "maxOperations": 0, "maxPayloadSize": 0},
		"filter": map[string]any{"supported": true, "maxResults": maxPage},
		"authenticationSchemes": []any{map[string]any{
			"type": "oauthbearertoken", "name": "Token", "description": "O token criado em Configurações > Acesso, no cabeçalho Authorization", "primary": true,
		}},
		"meta": Meta{ResourceType: "ServiceProviderConfig", Location: base + "/ServiceProviderConfig"},
	}
}

type resourceType struct {
	Schemas  []string `json:"schemas"`
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Endpoint string   `json:"endpoint"`
	Schema   string   `json:"schema"`
	Meta     Meta     `json:"meta"`
}

// ResourceTypes diz o que há: pessoas e grupos.
func ResourceTypes(base string) List {
	list := []resourceType{{ID: "User", Endpoint: "/Users", Schema: userSchema}, {ID: "Group", Endpoint: "/Groups", Schema: groupSchema}}
	for i, t := range list {
		list[i].Schemas, list[i].Name = []string{"urn:ietf:params:scim:schemas:core:2.0:ResourceType"}, t.ID
		list[i].Meta = Meta{ResourceType: "ResourceType", Location: base + "/ResourceTypes/" + t.ID}
	}
	return listOf(list, len(list), 1)
}

type attribute struct {
	Name          string      `json:"name"`
	Type          string      `json:"type"`
	MultiValued   bool        `json:"multiValued"`
	Description   string      `json:"description"`
	Required      bool        `json:"required"`
	CaseExact     bool        `json:"caseExact"`
	Mutability    string      `json:"mutability"`
	Returned      string      `json:"returned"`
	Uniqueness    string      `json:"uniqueness"`
	SubAttributes []attribute `json:"subAttributes,omitempty"`
}

type schema struct {
	Schemas     []string    `json:"schemas"`
	ID          string      `json:"id"`
	Name        string      `json:"name"`
	Description string      `json:"description"`
	Attributes  []attribute `json:"attributes"`
	Meta        Meta        `json:"meta"`
}

func field(name, kind, about string, sub ...attribute) attribute {
	return attribute{Name: name, Type: kind, Description: about, Mutability: "readWrite", Returned: "default", Uniqueness: "none", SubAttributes: sub}
}

// Schemas descreve o que é guardado de uma pessoa e de um grupo.
func Schemas(base string) List {
	userName, externalID := field("userName", "string", "O nome de entrada no provedor"), field("externalId", "string", "O identificador fixo da pessoa no provedor, o mesmo que o login traz")
	userName.Required, userName.Uniqueness = true, "server"
	externalID.Required, externalID.Uniqueness, externalID.CaseExact = true, "server", true
	emails := field("emails", "complex", "Só o principal é guardado", field("value", "string", "O e-mail"), field("type", "string", "Sempre work"), field("primary", "boolean", "Sempre verdadeiro"))
	emails.MultiValued = true
	name, id := field("displayName", "string", "O nome do grupo"), field("externalId", "string", "O identificador do grupo no provedor")
	name.Required, name.Uniqueness, id.Uniqueness, id.CaseExact = true, "server", "server", true
	members := field("members", "complex", "Quem está nele. A busca não os traz: leia um grupo pelo id", field("value", "string", "O id da pessoa aqui"), field("type", "string", "Sempre User"))
	members.MultiValued = true
	list := []schema{{
		ID: userSchema, Name: "User", Description: "Pessoa",
		Attributes: []attribute{
			userName, externalID, field("displayName", "string", "O nome mostrado"),
			field("name", "complex", "O nome em partes", field("formatted", "string", "Inteiro"), field("givenName", "string", "Primeiro nome"), field("familyName", "string", "Sobrenome")),
			emails, field("active", "boolean", "Falso bloqueia a conta na hora"),
		},
	}, {ID: groupSchema, Name: "Group", Description: "Grupo, que dá os times que quem administra a plataforma ligou a ele", Attributes: []attribute{name, id, members}}}
	for i, one := range list {
		list[i].Schemas, list[i].Meta = []string{"urn:ietf:params:scim:schemas:core:2.0:Schema"}, Meta{ResourceType: "Schema", Location: base + "/Schemas/" + one.ID}
	}
	return listOf(list, len(list), 1)
}

// RetryAfter é o prazo em segundos, para o cabeçalho.
func (e *Error) RetryAfter() string { return strconv.Itoa(int(e.Retry / time.Second)) }

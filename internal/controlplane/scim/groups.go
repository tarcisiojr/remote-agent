package scim

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/ids"
)

// Este arquivo atende /Groups. Um grupo só vale num time se quem administra o ligou a ele: quem
// põe e tira as pessoas é o pacote access, por Follow.

const (
	// maxMembers é quantas pessoas um grupo tem, e quantas um pedido traz.
	maxMembers = 5000
	// maxGroups é quantos grupos um provedor pode mandar.
	maxGroups = 1000
	// maxGroupOperations é quantas mudanças um PATCH de grupo traz: há provedores que mandam uma
	// por pessoa.
	maxGroupOperations = 1000
	// followTime é quanto um pedido espera os times mudarem. O resto fica com Watch.
	followTime = 20 * time.Second
	// keptEvery é de quanto em quanto tempo se avisa de que alguém fora do grupo ainda administra.
	keptEvery = 24 * time.Hour
)

type memberBody struct {
	Value string `json:"value"`
	Type  string `json:"type,omitempty"`
	Ref   string `json:"$ref,omitempty"`
}

// groupBody é um grupo no JSON do padrão. Sem members, ficam os que estão: um campo esquecido
// não esvazia um time.
type groupBody struct {
	ExternalID  *string       `json:"externalId"`
	DisplayName string        `json:"displayName"`
	Members     *[]memberBody `json:"members"`
}

// Group é a resposta.
type Group struct {
	Schemas     []string      `json:"schemas"`
	ID          string        `json:"id"`
	ExternalID  string        `json:"externalId,omitempty"`
	DisplayName string        `json:"displayName"`
	Members     *[]memberBody `json:"members,omitempty"`
	Meta        Meta          `json:"meta"`
}

func (c Caller) group(g cp.DirectoryGroup, base string, members bool) Group {
	out := Group{
		Schemas: []string{groupSchema}, ID: g.ID, ExternalID: g.ExternalID, DisplayName: g.Name,
		Meta: Meta{ResourceType: "Group", Created: &g.CreatedAt, LastModified: &g.UpdatedAt, Location: base + "/Groups/" + g.ID},
	}
	if members {
		list := make([]memberBody, len(g.Members))
		for i, id := range g.Members {
			list[i] = memberBody{Value: id, Type: "User", Ref: base + "/Users/" + id}
		}
		out.Members = &list
	}
	return out
}

func memberIDs(list []memberBody) ([]string, error) {
	if len(list) > maxMembers {
		return nil, tooMany()
	}
	out := make([]string, len(list))
	for i, m := range list {
		if out[i] = m.Value; m.Value == "" || !clean(m.Value, maxText) {
			return nil, bad(invalidValue, "cada membro tem em value o id de uma pessoa")
		}
	}
	return out, nil
}

func tooMany() error {
	return bad(invalidValue, "um grupo, e um pedido, têm até %d membros", maxMembers)
}

func parseGroup(raw []byte) (groupBody, error) {
	var b groupBody
	if json.Unmarshal(raw, &b) != nil {
		return b, bad(invalidSyntax, "o corpo não é um grupo em JSON, como o padrão descreve")
	}
	return b, nil
}

func (b groupBody) put(g *cp.DirectoryGroup) error {
	g.Name = b.DisplayName
	if b.ExternalID != nil {
		g.ExternalID = *b.ExternalID
	}
	if b.Members == nil {
		return nil
	}
	var err error
	g.Members, err = memberIDs(*b.Members)
	return err
}

func checkGroup(g cp.DirectoryGroup) error {
	switch {
	case g.Name == "" || !clean(g.Name, maxText):
		return bad(invalidValue, "displayName é obrigatório, com até %d caracteres", maxText)
	case !clean(g.ExternalID, maxText):
		return bad(invalidValue, "externalId tem até %d caracteres", maxText)
	case len(g.Members) > maxMembers:
		return tooMany()
	}
	return nil
}

// oneMember é o caminho de um membro só, como members[value eq "scu-1"].
var oneMember = regexp.MustCompile(`^(?i:members)\[\s*(?i:value)\s+(?i:eq)\s+("(?:[^"\\]|\\.)*")\s*\]$`)

// groupPatch junta as operações de um PATCH. Os membros ficam num conjunto: são milhares.
type groupPatch struct {
	*cp.DirectoryGroup
	members map[string]bool
	named   int // quantos membros o pedido trouxe
}

// patchGroup aplica as operações, na ordem.
func patchGroup(g *cp.DirectoryGroup, ops []operation) error {
	p := &groupPatch{DirectoryGroup: g, members: map[string]bool{}}
	for _, id := range g.Members {
		p.members[id] = true
	}
	for _, op := range ops {
		kind := strings.ToLower(op.Op)
		if kind != "add" && kind != "replace" && kind != "remove" {
			return bad(invalidSyntax, "a operação %q não existe; são add, replace e remove", op.Op)
		}
		if op.Path != "" {
			if err := p.apply(kind, op.Path, op.Value); err != nil {
				return err
			}
			continue
		}
		var fields map[string]json.RawMessage
		if kind == "remove" {
			return bad(noTarget, "remove precisa de um caminho (path)")
		}
		if json.Unmarshal(op.Value, &fields) != nil || fields == nil {
			return bad(invalidValue, "sem o caminho (path) de um campo, value é um objeto com os campos")
		}
		for _, path := range slices.Sorted(maps.Keys(fields)) {
			if low := strings.ToLower(path); low == "schemas" || low == "id" || low == "meta" {
				continue // repetidos do recurso, e não um pedido de mudança
			}
			if err := p.apply(kind, path, fields[path]); err != nil {
				return err
			}
		}
	}
	g.Members = slices.Collect(maps.Keys(p.members))
	return nil
}

func (p *groupPatch) apply(kind, original string, value json.RawMessage) error {
	path := strings.TrimSpace(original)
	if prefix := groupSchema + ":"; len(path) > len(prefix) && strings.EqualFold(path[:len(prefix)], prefix) {
		path = path[len(prefix):]
	}
	if m := oneMember.FindStringSubmatch(path); m != nil {
		var id string
		if kind != "remove" || json.Unmarshal([]byte(m[1]), &id) != nil {
			return bad(invalidPath, "um membro pelo filtro só se remove")
		}
		delete(p.members, id)
		return nil
	}
	low := strings.ToLower(path)
	switch {
	case low == "members":
		return p.setMembers(kind, value)
	case low == "displayname" || low == "externalid":
		var text string
		if kind != "remove" && json.Unmarshal(value, &text) != nil {
			return bad(invalidValue, "o valor de %q é um texto", original)
		}
		if low == "externalid" {
			p.ExternalID = text
		} else {
			p.Name = text
		}
		return nil
	case low == "id" || low == "meta" || low == "schemas":
		return bad(mutability, "%q é só de leitura", original)
	case strings.HasPrefix(low, "urn:"):
		return nil // uma extensão, que não guardamos
	}
	return bad(invalidPath, "o caminho %q não existe num grupo", original)
}

func (p *groupPatch) setMembers(kind string, value json.RawMessage) error {
	none := len(value) == 0 || string(value) == "null"
	if none && kind != "remove" {
		return bad(invalidValue, "members é a lista das pessoas, com value em cada uma")
	}
	if none {
		clear(p.members)
		return nil
	}
	var list []memberBody
	if json.Unmarshal(value, &list) != nil {
		var one memberBody
		if json.Unmarshal(value, &one) != nil {
			return bad(invalidValue, "members é a lista das pessoas, com value em cada uma")
		}
		list = []memberBody{one}
	}
	if p.named += len(list); p.named > maxMembers {
		return tooMany()
	}
	who, err := memberIDs(list)
	if err != nil {
		return err
	}
	if kind == "replace" {
		clear(p.members)
	}
	for _, id := range who {
		if kind == "remove" {
			delete(p.members, id)
		} else {
			p.members[id] = true
		}
	}
	return nil
}

// FindGroups busca grupos, sem os membros.
func (s *Service) FindGroups(ctx context.Context, c Caller, q Query, base string) (List, error) {
	find, start, err := s.parseQuery(ctx, c, q, groups)
	if err != nil {
		return List{}, err
	}
	list, total, err := s.store.FindDirectoryGroups(ctx, c.provider, find)
	if err != nil {
		return List{}, err
	}
	out := make([]Group, len(list))
	for i, g := range list {
		out[i] = c.group(g, base, false)
	}
	return listOf(out, total, start), nil
}

// GetGroup devolve um grupo. excluded são os campos que o provedor não quer.
func (s *Service) GetGroup(ctx context.Context, c Caller, id, excluded, base string) (Group, error) {
	if !idForm.MatchString(id) {
		return Group{}, cp.ErrNotFound
	}
	list, _, err := s.store.FindDirectoryGroups(ctx, c.provider, cp.DirectoryQuery{Field: cp.DirectoryByID, Value: id, Limit: 1})
	if err != nil {
		return Group{}, err
	}
	if len(list) == 0 {
		return Group{}, cp.ErrNotFound
	}
	return c.group(list[0], base, !slices.Contains(strings.Split(strings.ToLower(excluded), ","), "members")), nil
}

// CreateGroup guarda um grupo. Ele ainda não dá time nenhum: alguém precisa ligá-lo.
func (s *Service) CreateGroup(ctx context.Context, c Caller, raw []byte, base string) (Group, error) {
	body, err := parseGroup(raw)
	if err != nil {
		return Group{}, s.note(ctx, c, err)
	}
	g := cp.DirectoryGroup{ID: ids.New("scg-"), Provider: c.provider, CreatedAt: s.now().UTC()}
	if err := errors.Join(body.put(&g), checkGroup(g)); err != nil {
		return Group{}, s.note(ctx, c, err)
	}
	_, total, err := s.store.FindDirectoryGroups(ctx, c.provider, cp.DirectoryQuery{})
	if err != nil {
		return Group{}, err
	}
	if total >= maxGroups {
		return Group{}, s.note(ctx, c, &Error{Status: 403, Detail: "o provedor já mandou o máximo de grupos"})
	}
	out, err := s.store.CreateDirectoryGroup(ctx, g)
	if err != nil {
		return Group{}, s.groupFailed(ctx, c, g.ID, g.Name, err)
	}
	s.platform.Audit(context.WithoutCancel(ctx), author(c.name), "directory.group_create", out.Group.ID, fmt.Sprintf("%s, com %d", g.Name, out.Added))
	s.regrouped(ctx, c, out)
	return c.group(out.Group, base, true), nil
}

// ReplaceGroup troca um grupo inteiro.
func (s *Service) ReplaceGroup(ctx context.Context, c Caller, id string, raw []byte, base string) (Group, error) {
	body, err := parseGroup(raw)
	if err != nil {
		return Group{}, s.note(ctx, c, err)
	}
	g, err := s.changeGroup(ctx, c, id, body.put)
	return c.group(g, base, true), err
}

// PatchGroup muda parte de um grupo.
func (s *Service) PatchGroup(ctx context.Context, c Caller, id string, raw []byte) error {
	ops, err := parsePatch(raw, maxGroupOperations)
	if err != nil {
		return s.note(ctx, c, err)
	}
	_, err = s.changeGroup(ctx, c, id, func(g *cp.DirectoryGroup) error { return patchGroup(g, ops) })
	return err
}

func (s *Service) changeGroup(ctx context.Context, c Caller, id string, change func(*cp.DirectoryGroup) error) (cp.DirectoryGroup, error) {
	if !idForm.MatchString(id) {
		return cp.DirectoryGroup{}, cp.ErrNotFound
	}
	name := ""
	out, err := s.store.ChangeDirectoryGroup(ctx, c.provider, id, s.now().UTC(), func(g *cp.DirectoryGroup) error {
		name = g.Name
		if err := change(g); err != nil {
			return err
		}
		return checkGroup(*g)
	})
	if err != nil {
		return cp.DirectoryGroup{}, s.groupFailed(ctx, c, id, name, err)
	}
	if detail := regroup(out); detail != "" {
		s.platform.Audit(context.WithoutCancel(ctx), author(c.name), "directory.group_update", id, detail)
	}
	s.regrouped(ctx, c, out)
	return out.Group, nil
}

// DeleteGroup apaga um grupo; quem estava num time por ele sai.
func (s *Service) DeleteGroup(ctx context.Context, c Caller, id string) error {
	if !idForm.MatchString(id) {
		return cp.ErrNotFound
	}
	was, err := s.GetGroup(ctx, c, id, "members", "")
	if err != nil {
		return err
	}
	out, err := s.store.ChangeDirectoryGroup(ctx, c.provider, id, s.now().UTC(), nil)
	if err != nil {
		return s.groupFailed(ctx, c, id, was.DisplayName, err)
	}
	s.platform.Audit(context.WithoutCancel(ctx), author(c.name), "directory.group_delete", id, fmt.Sprintf("%s, com %d", out.Before.Name, out.Removed))
	s.follow(ctx, c.provider, "")
	return nil
}

// regroup diz, para a auditoria, o que mudou; vazio, nada: o provedor reenvia todos.
func regroup(out cp.DirectoryGroupChange) string {
	name := out.Group.Name
	if out.Before.Name != name {
		name = fmt.Sprintf("de %q para %q", out.Before.Name, name)
	} else if out.Added+out.Removed == 0 && out.Before.ExternalID == out.Group.ExternalID {
		return ""
	}
	if out.Added > 0 {
		name += fmt.Sprintf(", entraram %d", out.Added)
	}
	if out.Removed > 0 {
		name += fmt.Sprintf(", saíram %d", out.Removed)
	}
	return name
}

// regrouped leva a mudança aos times, e avisa do grupo que deixou de ser o que alguém ligou.
func (s *Service) regrouped(ctx context.Context, c Caller, out cp.DirectoryGroupChange) {
	s.follow(ctx, c.provider, "")
	if out.Before.Name == out.Group.Name {
		return
	}
	rules, err := s.store.LoginGroups(ctx, c.provider)
	if err != nil {
		s.log.WarnContext(ctx, "as ligações do grupo que mudou não foram conferidas", "grupo", out.Group.ID, "erro", err)
		return
	}
	if !rules.ActiveSCIM() {
		return
	}
	links := append([]cp.GroupLink{{Group: rules.AdminGroup, GroupID: rules.AdminGroupID}}, rules.Links...)
	for _, l := range links {
		switch {
		case out.Before.ID != "" && l.GroupID == out.Group.ID && l.Group != out.Group.Name:
			s.unsettled(ctx, c, out.Group.ID, fmt.Sprintf("o grupo %q, ligado a um time, passou a se chamar %q. Ninguém mais entra por ele até alguém conferir a ligação", l.Group, out.Group.Name))
			return
		case out.Before.ID == "" && l.GroupID != "" && strings.EqualFold(l.Group, out.Group.Name):
			s.unsettled(ctx, c, out.Group.ID, fmt.Sprintf("chegou outro grupo %q, com o nome de um que estava ligado a um time. Ele não herda a ligação: escolha-o de novo, se for o mesmo", out.Group.Name))
			return
		}
	}
}

// unsettled registra que um grupo ligado mudou e espera alguém conferir. Cada grupo tem o seu
// aviso, uma vez por hora, até o limite dela: um não esconde o outro.
func (s *Service) unsettled(ctx context.Context, c Caller, id, problem string) {
	ctx = context.WithoutCancel(ctx)
	s.problem(ctx, c.provider, problem)
	if s.claim(ctx, c.provider, "group:"+id, recordEvery) {
		s.platform.Audit(ctx, author(c.name), "directory.refused", c.provider, problem)
	}
	if s.claim(ctx, c.provider, "group_told:"+id, noticeEvery) {
		s.tellSome(ctx, c.provider, c.name, "group_name", problem)
	}
}

// follow deixa os times como os grupos dizem agora. O que não termina a tempo fica com Watch: o
// grupo já está guardado, e o provedor não precisa repetir.
func (s *Service) follow(ctx context.Context, provider, accountID string) {
	if s.Follow == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), followTime)
	defer cancel()
	if err := s.Follow(ctx, provider, accountID); err != nil {
		s.Behind(context.WithoutCancel(ctx), provider, err)
	}
}

// followPerson acerta os times de uma pessoa que o provedor mudou. Sem conta, não há time a mudar.
// Desligada, o bloqueio já a cortou: a resposta não espera, e Watch acerta o que faltar.
func (s *Service) followPerson(ctx context.Context, u cp.DirectoryUser) {
	switch {
	case u.AccountID == "":
	case u.Off():
		s.wake()
	default:
		s.follow(ctx, u.Provider, u.AccountID)
	}
}

// Behind anota que os times ainda não estão como os grupos dizem, e pede a Watch que termine.
func (s *Service) Behind(ctx context.Context, provider string, err error) {
	s.log.WarnContext(ctx, "times ainda por acertar com os grupos do SCIM", "provedor", provider, "erro", err)
	if !errors.Is(err, context.DeadlineExceeded) {
		s.refused(ctx, provider, "teams", "", "nem todos os times ficaram como os grupos dizem. A plataforma tenta de novo sozinha")
	}
	s.wake()
}

// KeptAdmin avisa de quem saiu do grupo dos administradores e continua sendo.
func (s *Service) KeptAdmin(ctx context.Context, provider string, person cp.User) {
	if s.claim(ctx, provider, "kept_admin:"+person.ID, keptEvery) {
		s.refused(ctx, provider, "group_admin", person.ID, person.Email+" saiu do grupo dos administradores, mas é o último que consegue entrar, e continua sendo. Escolha outro")
	}
}

// groupFailed anota a recusa de uma mudança num grupo.
func (s *Service) groupFailed(ctx context.Context, c Caller, id, name string, err error) error {
	switch {
	case errors.Is(err, cp.ErrLeavesBrake):
		s.refused(ctx, c.provider, "leaves", id, fmt.Sprintf("o freio segurou uma mudança no grupo %q: ela tiraria pessoas demais dos times em uma hora. Se estiver certa, aumente o limite", name))
	case errors.Is(err, cp.ErrConflict):
		return &Error{Status: 409, Type: uniqueness, Detail: "já existe um grupo com este displayName ou externalId"}
	default:
		return s.note(ctx, c, err)
	}
	return err
}

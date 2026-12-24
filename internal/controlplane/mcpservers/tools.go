package mcpservers

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"unicode"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/protocol"
)

// Tool é uma ferramenta que o servidor oferece.
type Tool struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	// Allowed diz se os agentes a recebem.
	Allowed bool `json:"allowed"`
	// Changed diz que ela é nova, ou mudou, desde a última vez em que alguém conferiu.
	Changed bool `json:"changed"`
}

// Report é o que o teste achou.
type Report struct {
	Tools []Tool `json:"tools"`
	// Reason é por que ele não respondeu; vazio, respondeu.
	Reason Reason `json:"reason,omitempty"`
	// Login é onde se faz o login, num servidor que pede o de cada pessoa.
	Login *FoundLogin `json:"login,omitempty"`
}

// maxShown é quanto da descrição de uma ferramenta a tela recebe.
const maxShown = 500

// Test pergunta ao servidor que ferramentas ele tem, como o agente faria. Quem testa está
// conferindo: o que mudou desde a última vez deixa de ser novidade.
func (s *Service) Test(ctx context.Context, user cp.User, id string) (Report, error) {
	srv, err := s.mine(ctx, user, id)
	if err != nil {
		return Report{}, err
	}
	policy, err := s.policyFor(ctx, srv.ProfileRef)
	if err != nil {
		return Report{}, err
	}
	hosts, err := s.networks.TargetHosts(ctx, cp.NetworkTarget{TeamID: srv.TeamID})
	if err != nil {
		return Report{}, err
	}
	if !cp.HostWithin(hosts, srv.Host()) {
		return Report{Tools: []Tool{}, Reason: ReasonNetwork}, nil
	}
	var headers map[string]string
	var login cp.MCPLogin
	var found *FoundLogin
	if srv.Auth == cp.MCPOAuth {
		if found, err = s.findLogin(ctx, user, srv); err != nil {
			var failed *Failure
			if !errors.As(err, &failed) {
				return Report{}, err
			}
			return Report{Tools: []Tool{}, Reason: failed.Reason, Login: found}, nil
		}
		// As ferramentas só aparecem com a conta de quem testa.
		var token string
		if login, token, err = s.ownToken(ctx, user, srv); err != nil || token == "" {
			return Report{Tools: []Tool{}, Login: found}, err
		}
		headers = bearer(token)
	} else if headers, err = s.headers(ctx, srv); err != nil {
		return Report{}, err
	}
	leave, ok := s.busy.enter("teste:" + user.ID)
	if !ok {
		return Report{}, fmt.Errorf("%w: %w", cp.ErrConflict, errBusy)
	}
	defer leave()
	var tools []*mcp.Tool
	err = s.send(ctx, srv, login, headers, func(headers map[string]string) (err error) {
		tools, err = s.client.tools(ctx, srv, headers, limitsOf(policy))
		return err
	})
	var waits hold
	if errors.As(err, &waits) { // o login de quem testa precisa ser refeito, e a tela já diz
		return Report{Tools: []Tool{}, Login: found}, nil
	}
	if err != nil {
		var failed *Failure
		if !errors.As(err, &failed) {
			failed = &Failure{Reason: ReasonRejected} // o texto do erro é do servidor
		}
		s.warn(ctx, srv, failed.cause)
		return Report{Tools: []Tool{}, Reason: failed.Reason, Login: found}, nil
	}
	defer s.lock(id)()
	now, err := s.store.GetMCPServer(ctx, id)
	if err != nil {
		return Report{}, err
	}
	if now.URL != srv.URL {
		return Report{}, fmt.Errorf("%w: o servidor mudou durante o teste; teste de novo", cp.ErrConflict)
	}
	seen := prints(tools)
	changed := append(differs(now, seen), now.Changed...)
	out := Report{Tools: []Tool{}, Login: found}
	for _, t := range tools {
		if cp.ValidMCPTool(t.Name) {
			out.Tools = append(out.Tools, Tool{t.Name, plain(t.Description), srv.Allows(t.Name), slices.Contains(changed, t.Name)})
		}
	}
	slices.SortFunc(out.Tools, func(a, b Tool) int { return cmp.Compare(a.Name, b.Name) })
	return out, s.store.SetMCPServerTools(ctx, id, seen, nil, false)
}

// plain deixa a descrição num texto curto, sem caracteres que se escondem.
func plain(text string) string {
	runes := []rune(strings.Join(strings.Fields(text), " "))
	runes = slices.DeleteFunc(runes, func(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) })
	if len(runes) > maxShown {
		return string(runes[:maxShown]) + "…"
	}
	return string(runes)
}

// prints resume cada ferramenta: tudo o que o agente lê dela.
func prints(tools []*mcp.Tool) map[string]string {
	out := map[string]string{}
	for _, t := range tools {
		if cp.ValidMCPTool(t.Name) {
			out[t.Name] = protocol.HashJSON(t)
		}
	}
	return out
}

// differs são as ferramentas liberadas que são novas ou mudaram desde a última conferência.
// Sem nenhuma, não há o que comparar.
func differs(srv cp.MCPServer, now map[string]string) []string {
	out := []string{}
	if len(srv.Seen) == 0 {
		return out
	}
	for _, name := range slices.Sorted(maps.Keys(now)) {
		// Com o login de cada pessoa, cada conta pode ver ferramentas diferentes: uma que falta na
		// conferência pode ser só de outra conta.
		if srv.Auth == cp.MCPOAuth && srv.Seen[name] == "" {
			continue
		}
		if srv.Allows(name) && srv.Seen[name] != now[name] {
			out = append(out, name)
		}
	}
	return out
}

// maxChanged é quantas ferramentas que mudaram ficam apontadas em cada servidor.
const maxChanged = 50

// compare confere as ferramentas que um agente recebeu de used com as que alguém aprovou, e
// avisa quem cuida do servidor, uma vez até alguém testar: um que inventa um nome a cada pedido
// não enche os avisos nem a auditoria. Uma falha aqui não para o agente.
func (s *Service) compare(ctx context.Context, used cp.MCPServer, tools []*mcp.Tool) {
	ctx = context.WithoutCancel(ctx)
	defer s.lock(used.ID)()
	srv, err := s.store.GetMCPServer(ctx, used.ID)
	if err != nil || srv.URL != used.URL { // o endereço mudou no meio: esta lista é do outro
		return
	}
	now := prints(tools)
	if len(srv.Seen) == 0 {
		if len(now) > 0 {
			_ = s.store.SetMCPServerTools(ctx, srv.ID, now, nil, srv.Noticed)
		}
		return
	}
	// O que já se apontou continua, mesmo que tenha voltado ao que era, enquanto existir.
	changed := differs(srv, now)
	for _, name := range srv.Changed {
		if _, ok := now[name]; ok && !slices.Contains(changed, name) {
			changed = append(changed, name)
		}
	}
	slices.Sort(changed)
	total := len(changed)
	changed = changed[:min(total, maxChanged)]
	if slices.Equal(changed, srv.Changed) {
		return
	}
	if err := s.store.SetMCPServerTools(ctx, srv.ID, srv.Seen, changed, true); err != nil || srv.Noticed {
		return // sem o registro, o aviso se repetiria a cada pedido
	}
	list := strings.Join(changed[:min(total, 5)], ", ")
	if total > 5 {
		list += fmt.Sprintf(" e mais %d", total-5)
	}
	s.record(ctx, cp.Platform, "changed", srv, "ferramentas novas ou diferentes: "+list)
	text := fmt.Sprintf("O servidor MCP %s mudou desde que alguém o conferiu: %s. Os agentes já recebem a versão nova. Veja em Configurações → Perfis e teste de novo.", srv.Name, list)
	for _, u := range s.keepers(ctx, srv) {
		s.sandboxes.Notify(u.ID, text)
	}
}

// keepers são as pessoas a avisar: quem salvou o servidor ou, se ela não cuida mais dele, quem
// cuida hoje. Num time, os maintainers; sem nenhum, a administração.
func (s *Service) keepers(ctx context.Context, srv cp.MCPServer) []cp.User {
	people, err := s.store.ListUsers(ctx)
	if err != nil {
		s.warn(ctx, srv, err)
		return nil
	}
	var all, team []cp.User
	for _, u := range people {
		switch {
		case u.Disabled || canManage(u, srv.ProfileRef) != nil:
		case u.ID == srv.SavedBy:
			return []cp.User{u}
		case slices.ContainsFunc(u.Teams, func(m cp.Membership) bool { return m.TeamID == srv.TeamID && m.Role == cp.TeamMaintainer }):
			team = append(team, u)
		default:
			all = append(all, u)
		}
	}
	if len(team) > 0 {
		return team
	}
	return all
}

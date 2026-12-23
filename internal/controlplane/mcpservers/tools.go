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
	headers, err := s.headers(ctx, srv)
	if err != nil {
		return Report{}, err
	}
	leave, ok := s.busy.enter("teste:" + user.ID)
	if !ok {
		return Report{}, fmt.Errorf("%w: %w", cp.ErrConflict, errBusy)
	}
	defer leave()
	found, err := s.client.tools(ctx, srv, headers, limitsOf(policy))
	if err != nil {
		var failed *Failure
		if !errors.As(err, &failed) {
			failed = &Failure{ReasonRejected} // o texto do erro é do servidor
		}
		return Report{Tools: []Tool{}, Reason: failed.Reason}, nil
	}
	defer s.lock(id)()
	now, err := s.store.GetMCPServer(ctx, id)
	if err != nil {
		return Report{}, err
	}
	if now.URL != srv.URL {
		return Report{}, fmt.Errorf("%w: o servidor mudou durante o teste; teste de novo", cp.ErrConflict)
	}
	seen := prints(found)
	changed := append(differs(now, seen), now.Changed...)
	out := Report{Tools: []Tool{}}
	for _, t := range found {
		if cp.ValidMCPTool(t.Name) {
			out.Tools = append(out.Tools, Tool{t.Name, plain(t.Description), srv.Allows(t.Name), slices.Contains(changed, t.Name)})
		}
	}
	slices.SortFunc(out.Tools, func(a, b Tool) int { return cmp.Compare(a.Name, b.Name) })
	return out, s.store.SetMCPServerTools(ctx, id, seen, nil)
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
		if srv.Allows(name) && srv.Seen[name] != now[name] {
			out = append(out, name)
		}
	}
	return out
}

// compare confere as ferramentas que um agente vai receber com as que alguém aprovou, e
// avisa quem cadastrou o servidor, uma vez por ferramenta. Uma falha aqui não para o agente.
func (s *Service) compare(ctx context.Context, id string, tools []*mcp.Tool) {
	ctx = context.WithoutCancel(ctx)
	defer s.lock(id)()
	srv, err := s.store.GetMCPServer(ctx, id)
	if err != nil {
		return
	}
	now := prints(tools)
	if len(srv.Seen) == 0 {
		if len(now) > 0 {
			_ = s.store.SetMCPServerTools(ctx, id, now, srv.Changed)
		}
		return
	}
	fresh := slices.DeleteFunc(differs(srv, now), func(name string) bool { return slices.Contains(srv.Changed, name) })
	if len(fresh) == 0 {
		return
	}
	if err := s.store.SetMCPServerTools(ctx, id, srv.Seen, append(srv.Changed, fresh...)); err != nil {
		return // sem o registro, o aviso se repetiria a cada pedido
	}
	list := strings.Join(fresh[:min(len(fresh), 5)], ", ")
	if len(fresh) > 5 {
		list += fmt.Sprintf(" e mais %d", len(fresh)-5)
	}
	s.record(ctx, cp.Platform, "changed", srv, "ferramentas novas ou diferentes: "+list)
	s.sandboxes.Notify(srv.SavedBy, fmt.Sprintf("O servidor MCP %s mudou desde que você o conferiu: %s. Os agentes já recebem a versão nova. Veja em Configurações → Perfis e teste de novo.", srv.Name, list))
}

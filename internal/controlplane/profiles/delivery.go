package profiles

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"time"
	"unicode/utf8"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/protocol"
)

// composition monta o que uma sandbox da pessoa, neste time, recebe. Sem personal, é a de
// um revisor: vale só o que é da organização e do time, também o que a pessoa dispensou.
func (s *Service) composition(ctx context.Context, owner cp.User, teamID string, files, personal bool) (Composition, error) {
	refs := []cp.ProfileRef{{Level: cp.ProfileOrg}}
	names := labels{person: owner.Name}
	// Quem saiu do time não recebe mais nada dele.
	inTeam := teamID != "" && cp.Can(owner, cp.ShareWithTeam, cp.Resource{TeamID: teamID})
	if inTeam {
		team, err := s.store.GetTeam(ctx, teamID)
		if err != nil {
			return Composition{}, err
		}
		names.team = team.Name
		refs = append(refs, cp.ProfileRef{Level: cp.ProfileTeam, TeamID: teamID})
	} else {
		teamID = ""
	}
	if personal {
		refs = append(refs, cp.ProfileRef{Level: cp.ProfilePerson, OwnerID: owner.ID})
	}
	policy, err := s.effectivePolicy(ctx, teamID)
	if err != nil {
		return Composition{}, err
	}
	items, err := s.store.ListProfileItems(ctx, refs, files)
	if err != nil {
		return Composition{}, err
	}
	dismissed, err := s.store.DismissedProfileItems(ctx, owner.ID)
	if err != nil {
		return Composition{}, err
	}
	if !personal {
		dismissed = nil
	}
	return compose(items, dismissed, policy, names), nil
}

// withServers acrescenta os servidores MCP que a sandbox recebe.
func (s *Service) withServers(ctx context.Context, c Composition, sb cp.Sandbox, owner cp.User) (Composition, error) {
	if s.MCP == nil {
		return c, nil
	}
	servers, err := s.MCP.ForSandbox(ctx, sb, owner)
	for _, srv := range servers {
		c.MCPServers = append(c.MCPServers, Server{ID: srv.ID, Level: srv.Level, Name: srv.Name, Description: srv.Description})
	}
	return c, err
}

// previewServers são os de uma sandbox nova, com os que a rede dela não alcança.
func (s *Service) previewServers(ctx context.Context, c Composition, user cp.User, of cp.NetworkTarget) (Composition, error) {
	if s.MCP == nil {
		return c, nil
	}
	servers, err := s.MCP.ForSandbox(ctx, cp.Sandbox{OwnerID: user.ID, TeamID: of.TeamID}, user)
	if err != nil {
		return c, err
	}
	out, err := s.MCP.Unreachable(ctx, of, servers)
	for _, srv := range servers {
		server := Server{ID: srv.ID, Level: srv.Level, Name: srv.Name, Description: srv.Description}
		if slices.Contains(out, srv.ID) {
			server.Blocked = "network"
		}
		c.MCPServers = append(c.MCPServers, server)
	}
	return c, err
}

// Preview é o que o agente de uma sandbox nova da pessoa receberia.
type Preview struct {
	Composition
	// Context é o texto inteiro, como o agente o lê.
	Context string `json:"context"`
}

// Preview compõe o perfil da pessoa num time (vazio: nenhum) e blueprint
// (vazio: o automático).
func (s *Service) Preview(ctx context.Context, user cp.User, teamID, blueprint string) (Preview, error) {
	if err := cp.CheckUse(user, teamID); err != nil {
		return Preview{}, err
	}
	bp, err := s.blueprints.Choose(ctx, user, cmp.Or(blueprint, cp.AutoBlueprint), "")
	if err != nil {
		return Preview{}, err
	}
	c, err := s.composition(ctx, user, teamID, true, true)
	if err == nil {
		c, err = s.previewServers(ctx, c, user, cp.NetworkTarget{BlueprintID: bp.ID, TeamID: teamID})
	}
	if err != nil {
		return Preview{}, err
	}
	policy, err := s.sandboxes.PolicyFor(ctx, teamID)
	if err != nil {
		return Preview{}, err
	}
	text := protocol.InsertProfile(s.sandboxes.AgentContext(bp, policy.Resources(bp, ""), policy.Sandbox), s.sandboxes.OrgContext(), c.Text())
	for i := range c.Skills {
		c.Skills[i].Files = nil
	}
	return Preview{Composition: c, Context: text}, nil
}

// ForSandbox monta o pacote da sandbox que o Relay autenticou e registra o que
// ofereceu. O que ela aplicou chega depois, em Applied.
func (s *Service) ForSandbox(ctx context.Context, sandboxID string) (protocol.Profile, error) {
	sb, owner, err := s.personal(ctx, sandboxID)
	if err != nil {
		return protocol.Profile{}, err
	}
	c, err := s.composition(ctx, owner, sb.TeamID, true, !sb.Reviewer())
	if err == nil {
		c, err = s.withServers(ctx, c, sb, owner)
	}
	if err != nil {
		return protocol.Profile{}, err
	}
	s.deliveries.Lock()
	defer s.deliveries.Unlock()
	record, err := s.store.SandboxProfile(ctx, sb.ID)
	if err != nil && !errors.Is(err, cp.ErrNotFound) {
		return protocol.Profile{}, err
	}
	bundle := c.bundle()
	record.SandboxID, record.OfferedHash, record.OfferedLayers = sb.ID, bundle.Hash, c.layers()
	return bundle, s.store.SetSandboxProfile(ctx, record)
}

// personal é a sandbox em que alguém trabalha: a de teste não leva o perfil de quem
// empresta a vaga.
func (s *Service) personal(ctx context.Context, sandboxID string) (cp.Sandbox, cp.User, error) {
	sb, owner, err := s.sandboxes.StartingSandbox(ctx, sandboxID)
	if err == nil && sb.Trial() {
		err = fmt.Errorf("%w: a sandbox de teste não recebe perfis", cp.ErrForbidden)
	}
	return sb, owner, err
}

// failureInterval é o mínimo entre duas falhas de uma sandbox na atividade. O
// agente alcança a rota e escreve o motivo; o painel mostra sempre o último.
const failureInterval = time.Hour

// Applied registra o que a sandbox disse ter aplicado. Só vale o último pacote
// que ela buscou: o resto não diz nada do que está em vigor nela.
func (s *Service) Applied(ctx context.Context, sandboxID string, result protocol.ProfileResult) error {
	sb, owner, err := s.personal(ctx, sandboxID)
	if err != nil {
		return err
	}
	s.deliveries.Lock()
	defer s.deliveries.Unlock()
	record, err := s.store.SandboxProfile(ctx, sb.ID)
	if err != nil && !errors.Is(err, cp.ErrNotFound) {
		return err
	}
	if result.Hash != "" && (record.OfferedHash == "" || result.Hash != record.OfferedHash) {
		return fmt.Errorf("%w: este não é o último perfil que a sandbox buscou", cp.ErrConflict)
	}
	if !utf8.ValidString(result.Error) || len(result.Error) > protocol.MaxProfileError {
		return invalid("o motivo da falha é texto de até %d bytes", protocol.MaxProfileError)
	}
	before := record
	record.SandboxID, record.Error = sb.ID, cleanError(result.Error)
	if record.Error == "" && result.Hash != "" {
		record.AppliedHash, record.AppliedLayers, record.AppliedAt = record.OfferedHash, record.OfferedLayers, s.now().UTC()
		if record.MCP = result.MCP; !record.MCP {
			record.AppliedLayers = withoutMCP(record.AppliedLayers)
		}
	}
	failed := record.Error != "" && record.Error != before.Error && s.now().Sub(before.FailureAuditedAt) >= failureInterval
	if failed {
		record.FailureAuditedAt = s.now().UTC()
	}
	if err := s.store.SetSandboxProfile(ctx, record); err != nil {
		return err
	}
	// A partida que não muda nada não enche a atividade.
	switch {
	case failed:
		s.sandboxes.Audit(ctx, owner, "sandbox.profile_failed", sb.ID, record.Error)
	case record.Error == "" && (record.AppliedHash != before.AppliedHash || !slices.Equal(record.AppliedLayers, before.AppliedLayers)) && (len(record.AppliedLayers) > 0 || len(before.AppliedLayers) > 0):
		s.sandboxes.Audit(ctx, owner, "sandbox.profile", sb.ID, describe(record))
	}
	return nil
}

// withoutMCP são as camadas que o agentd de antes dos servidores MCP aplica.
func withoutMCP(layers []cp.ProfileLayer) []cp.ProfileLayer {
	return slices.DeleteFunc(slices.Clone(layers), func(l cp.ProfileLayer) bool { return l.Kind == cp.ProfileMCP })
}

// cleanError deixa numa linha o que a sandbox escreveu.
func cleanError(text string) string {
	out := []rune{}
	for _, r := range text {
		if hidden(r) || r == '\n' || r == '\t' {
			r = ' '
		}
		out = append(out, r)
	}
	return string(out)
}

// describe resume o que está em vigor, sem os nomes: os das skills pessoais são
// só da pessoa.
func describe(p cp.SandboxProfile) string {
	count := map[cp.ProfileLevel]int{}
	for _, l := range p.AppliedLayers {
		count[l.Level]++
	}
	return fmt.Sprintf("organização: %d, time: %d, pessoa: %d, sha256=%s", count[cp.ProfileOrg], count[cp.ProfileTeam], count[cp.ProfilePerson], p.AppliedHash)
}

// SandboxView é o perfil em vigor numa sandbox, para o dono dela.
type SandboxView struct {
	// Applied é falso enquanto a sandbox não confirmou nenhum perfil.
	Applied   bool              `json:"applied"`
	AppliedAt *time.Time        `json:"appliedAt,omitempty"`
	Hash      string            `json:"hash"`
	Layers    []cp.ProfileLayer `json:"layers"`
	// Outdated diz que o perfil mudou desde então.
	Outdated bool `json:"outdated"`
	// NoMCP diz que há servidores MCP para ela, mas o programa dela é de antes deles.
	NoMCP bool   `json:"noMcp"`
	Error string `json:"error"`
}

// SandboxStatus diz o que a sandbox recebeu e se há perfil novo. É só do dono:
// a lista traz as skills pessoais dele.
func (s *Service) SandboxStatus(ctx context.Context, user cp.User, id string) (SandboxView, error) {
	sb, err := s.sandboxes.Get(ctx, user, cp.ReadWorkspace, id)
	if err != nil {
		return SandboxView{}, err
	}
	record, err := s.store.SandboxProfile(ctx, id)
	if err != nil && !errors.Is(err, cp.ErrNotFound) {
		return SandboxView{}, err
	}
	c, err := s.composition(ctx, user, sb.TeamID, false, true)
	if err == nil {
		c, err = s.withServers(ctx, c, sb, user)
	}
	if err != nil {
		return SandboxView{}, err
	}
	out := SandboxView{Applied: record.AppliedHash != "", Hash: record.AppliedHash, Layers: record.AppliedLayers, Error: record.Error}
	if out.Layers == nil {
		out.Layers = []cp.ProfileLayer{}
	}
	if out.Applied {
		out.AppliedAt = &record.AppliedAt
	}
	wanted := c.layers()
	if out.Applied && !record.MCP {
		// Aplicar de novo não os levaria: só outra sandbox.
		out.NoMCP = len(c.MCPServers) > 0
		wanted = withoutMCP(wanted)
	}
	out.Outdated = !slices.Equal(out.Layers, wanted)
	return out, nil
}

// Apply pede à sandbox ligada que aplique o perfil de agora. Vale para as
// sessões abertas depois.
func (s *Service) Apply(ctx context.Context, user cp.User, id string) (SandboxView, error) {
	sb, err := s.sandboxes.Get(ctx, user, cp.OpenSandbox, id)
	if err != nil {
		return SandboxView{}, err
	}
	if sb.State != cp.StateRunning {
		return SandboxView{}, fmt.Errorf("%w: a sandbox não está rodando; ela recebe o perfil quando for retomada", cp.ErrConflict)
	}
	if err := s.refresh(ctx, id); err != nil {
		return SandboxView{}, err
	}
	return s.SandboxStatus(ctx, user, id)
}

func (s *Service) refresh(ctx context.Context, id string) error {
	if s.applier == nil {
		return fmt.Errorf("%w: o Relay não está configurado", cp.ErrConflict)
	}
	if err := s.applier.ApplyProfile(ctx, id); err != nil {
		// O texto vem da sandbox e pode citar uma skill pessoal: só o status.
		status := 0
		if answer, ok := errors.AsType[interface {
			error
			HTTPStatus() int
		}](err); ok {
			status = answer.HTTPStatus()
		}
		s.log.WarnContext(ctx, "perfil não aplicado na sandbox", "sandbox", id, "status", status)
		return fmt.Errorf("%w: a sandbox não aplicou o perfil; suspenda e retome, ou crie outra se ela for antiga", cp.ErrConflict)
	}
	return nil
}

// Refresh atualiza uma sandbox que já estava ligada antes de o trabalho dela
// começar, como a reserva que um gatilho entrega a uma tarefa. Uma falha fica
// no registro: a tarefa não para por isso.
func (s *Service) Refresh(ctx context.Context, sandboxID string) { _ = s.refresh(ctx, sandboxID) }

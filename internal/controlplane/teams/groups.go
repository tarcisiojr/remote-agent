package teams

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"

	cp "remote-agents/internal/controlplane"
)

// errFixed recusa mudar à mão o que o próximo login desfaria.
var errFixed = fmt.Errorf("%w: esta pessoa está no time por um grupo do provedor de login; mude o grupo dela lá, ou a ligação em Configurações > Acesso", cp.ErrConflict)

// byGroup diz, na auditoria, que ninguém mudou o time à mão.
const byGroup = ", pelo grupo do provedor de login"

// FollowGroups deixa a pessoa só nos times que os grupos dela dão, entre os que um grupo
// deste provedor lhe deu. Quem foi incluído à mão continua como está, também se um grupo
// der o mesmo time. keep são os times em que ela fica, se está, sem que um grupo a ponha.
func (s *Service) FollowGroups(ctx context.Context, person cp.User, provider string, want map[string]cp.TeamRole, keep []string) error {
	had := map[string]cp.TeamRole{}
	for _, m := range person.Teams {
		if m.FromGroup != provider {
			continue
		}
		had[m.TeamID] = m.Role
		if _, stays := want[m.TeamID]; stays || slices.Contains(keep, m.TeamID) {
			continue
		}
		// Só se ainda for do grupo: quem administra pode tê-la incluído à mão neste meio-tempo.
		take := func() error { return s.store.RemoveGroupMember(ctx, m.TeamID, person.ID, provider) }
		if err := s.remove(ctx, cp.Platform, m.TeamID, person.ID, person.Email+byGroup, take); err != nil && !errors.Is(err, cp.ErrNotFound) {
			return err
		}
	}
	for _, teamID := range slices.Sorted(maps.Keys(want)) {
		role := want[teamID]
		err := s.store.PutGroupMember(ctx, teamID, person.ID, provider, role)
		if errors.Is(err, cp.ErrConflict) || errors.Is(err, cp.ErrNotFound) {
			continue // incluída à mão, ou o time ou a ligação acabou de ser apagado
		}
		if err != nil {
			return err
		}
		switch before, in := had[teamID]; {
		case !in:
			s.audit.Audit(context.WithoutCancel(ctx), cp.Platform, "team.member_add", teamID, person.Email+", "+string(role)+byGroup)
		case before != role:
			s.audit.Audit(context.WithoutCancel(ctx), cp.Platform, "team.member_role", teamID, person.Email+", "+string(role)+byGroup)
		}
	}
	return nil
}

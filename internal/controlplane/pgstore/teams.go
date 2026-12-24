package pgstore

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	cp "remote-agents/internal/controlplane"
)

// withinReach é o alcance de uma consulta por dono e time; os valores são os de
// reachArgs.
const withinReach = "($1 OR owner_id::text = $2 OR team_id = ANY($3::text[]))"

func reachArgs(r cp.Reach) []any { return []any{r.All, r.OwnerID, r.TeamIDs} }

// revision resume o nome e as regras de uma organização ou time.
const revision = "md5(name || chr(10) || policy::text)"

// changeSeen troca uma linha pela revisão que se viu. exists procura a linha: sem
// ela, é ErrNotFound; com ela, mudou desde então.
func (s *Store) changeSeen(ctx context.Context, seen, exists, update string, args ...any) error {
	err := s.changeOne(ctx, update, args...)
	if !errors.Is(err, cp.ErrNotFound) || seen == "" {
		return err
	}
	var found bool
	if err := s.pool.QueryRow(ctx, "SELECT EXISTS ("+exists+")", args[:1]...).Scan(&found); err != nil {
		return mapErr(err)
	}
	if found {
		return cp.ErrPolicyChanged
	}
	return err
}

// Organization devolve a organização da instalação.
func (s *Store) Organization(ctx context.Context) (cp.Organization, error) {
	var o cp.Organization
	err := s.pool.QueryRow(ctx, "SELECT name, policy, "+revision+" FROM organization").Scan(&o.Name, &o.Policy, &o.Revision)
	return o, mapErr(err)
}

// SetOrganization troca o nome e as regras.
func (s *Store) SetOrganization(ctx context.Context, o cp.Organization) error {
	return s.changeSeen(ctx, o.Revision, "SELECT 1 FROM organization WHERE $1::text IS NOT NULL",
		"UPDATE organization SET name = $1, policy = $2 WHERE $3 IN ('', "+revision+")", o.Name, o.Policy, o.Revision)
}

// querier é o banco ou uma transação.
type querier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
}

// securityRules lê as regras num comando só. lock trava a linha da organização.
func securityRules(ctx context.Context, db querier, lock string) (cp.SecurityRules, error) {
	r := cp.SecurityRules{APITokens: cp.DefaultAPITokenPolicy, Profiles: cp.DefaultProfilePolicy}
	var profiles *cp.ProfilePolicy
	var enabled *bool
	var maxDays, loginDays *int
	err := db.QueryRow(ctx, `SELECT o.policy, o.profile_policy, t.enabled, t.max_days, t.login_days
		FROM organization o LEFT JOIN api_token_policy t ON true `+lock).Scan(&r.TeamPolicy, &profiles, &enabled, &maxDays, &loginDays)
	if err != nil {
		return cp.SecurityRules{}, mapErr(err)
	}
	if profiles != nil {
		r.Profiles = *profiles
	}
	if enabled != nil && maxDays != nil && loginDays != nil {
		r.APITokens = cp.APITokenPolicy{Enabled: *enabled, MaxDays: *maxDays, LoginDays: *loginDays}
	}
	return r, nil
}

// SecurityRules devolve as regras de segurança da organização.
func (s *Store) SecurityRules(ctx context.Context) (cp.SecurityRules, error) {
	return securityRules(ctx, s.pool, "")
}

// SetSecurityRules as troca, todas ou nenhuma. A parte que não muda não é gravada:
// quem nunca a escolheu continua sem escolha.
func (s *Store) SetSecurityRules(ctx context.Context, r cp.SecurityRules, seen string, audit cp.AuditEntry) error {
	return s.inTx(ctx, func(tx pgx.Tx) error {
		// A linha das regras dos tokens pode ainda não existir: só a trava da tabela
		// impede que outro pedido a crie entre a conferência e a gravação.
		if _, err := tx.Exec(ctx, "LOCK TABLE api_token_policy IN SHARE ROW EXCLUSIVE MODE"); err != nil {
			return err
		}
		now, err := securityRules(ctx, tx, "FOR UPDATE OF o")
		if err != nil {
			return err
		}
		if now.Revision() != seen {
			return cp.ErrPolicyChanged
		}
		if _, err := tx.Exec(ctx, "UPDATE organization SET policy = $1", r.TeamPolicy); err != nil {
			return mapErr(err)
		}
		if r.Profiles != now.Profiles {
			if _, err := tx.Exec(ctx, "UPDATE organization SET profile_policy = $1", r.Profiles); err != nil {
				return mapErr(err)
			}
		}
		if r.APITokens != now.APITokens {
			if err := setAPITokenPolicy(ctx, tx, r.APITokens); err != nil {
				return err
			}
		}
		return s.appendAudit(ctx, tx, audit)
	})
}

// CreateTeam cria um time.
func (s *Store) CreateTeam(ctx context.Context, t cp.Team) error {
	_, err := s.pool.Exec(ctx, "INSERT INTO teams (id, name, policy) VALUES ($1, $2, $3)", t.ID, t.Name, t.Policy)
	return mapErr(err)
}

// UpdateTeam troca o nome e as regras do time.
func (s *Store) UpdateTeam(ctx context.Context, t cp.Team) error {
	return s.changeSeen(ctx, t.Revision, "SELECT 1 FROM teams WHERE id = $1",
		"UPDATE teams SET name = $2, policy = $3 WHERE id = $1 AND $4 IN ('', "+revision+")", t.ID, t.Name, t.Policy, t.Revision)
}

const teamCols = "id, name, policy, " + revision + ", (SELECT count(*) FROM team_members m WHERE m.team_id = teams.id), created_at"

func scanTeam(row pgx.Row) (cp.Team, error) {
	var t cp.Team
	err := row.Scan(&t.ID, &t.Name, &t.Policy, &t.Revision, &t.Members, &t.CreatedAt)
	return t, mapErr(err)
}

// GetTeam devolve um time.
func (s *Store) GetTeam(ctx context.Context, id string) (cp.Team, error) {
	return scanTeam(s.pool.QueryRow(ctx, "SELECT "+teamCols+" FROM teams WHERE id = $1", id))
}

// ListTeams traz os times por nome.
func (s *Store) ListTeams(ctx context.Context) ([]cp.Team, error) {
	rows, err := s.pool.Query(ctx, "SELECT "+teamCols+" FROM teams ORDER BY lower(name)")
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (cp.Team, error) { return scanTeam(row) })
}

// DeleteTeam apaga o time. As chaves estrangeiras devolvem os recursos ao dono.
func (s *Store) DeleteTeam(ctx context.Context, id string) error {
	return s.inTx(ctx, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, "DELETE FROM teams WHERE id = $1", id)
		if err != nil {
			return mapErr(err)
		}
		if tag.RowsAffected() == 0 {
			return cp.ErrNotFound
		}
		return syncTeamRuns(ctx, tx, id, "")
	})
}

// ListMembers traz os membros por nome.
func (s *Store) ListMembers(ctx context.Context, teamID string) ([]cp.Member, error) {
	rows, err := s.pool.Query(ctx, `SELECT u.id::text, u.name, u.email, m.role, m.from_group <> '', `+groupHolds+`, `+groupVia+` FROM team_members m JOIN users u ON u.id = m.user_id
		WHERE m.team_id = $1 ORDER BY lower(u.name), u.id`, teamID, s.SSOIssuer)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[cp.Member])
}

// AddMember põe a pessoa no time.
func (s *Store) AddMember(ctx context.Context, teamID, userID string, role cp.TeamRole) error {
	return s.changeOne(ctx, `INSERT INTO team_members (team_id, user_id, role)
		SELECT t.id, u.id, $3 FROM teams t, users u WHERE t.id = $1 AND u.id::text = $2`, teamID, userID, string(role))
}

// SetMemberRole muda o papel de quem está no time. Não readmite quem acabou de sair, e quem
// veio de um grupo continua sendo dele: o próximo login que o trouxer volta a mandar.
func (s *Store) SetMemberRole(ctx context.Context, teamID, userID string, role cp.TeamRole) error {
	return s.changeOne(ctx, "UPDATE team_members SET role = $3 WHERE team_id = $1 AND user_id::text = $2", teamID, userID, string(role))
}

// RemoveMember tira a pessoa do time e devolve a ela o que era dela.
func (s *Store) RemoveMember(ctx context.Context, teamID, userID string) error {
	return s.removeMember(ctx, teamID, userID, "")
}

// RemoveGroupMember faz o mesmo só se a pessoa ainda estiver lá pelo grupo do provedor.
func (s *Store) RemoveGroupMember(ctx context.Context, teamID, userID, provider string) error {
	return s.removeMember(ctx, teamID, userID, provider)
}

func (s *Store) removeMember(ctx context.Context, teamID, userID, provider string) error {
	return s.inTx(ctx, func(tx pgx.Tx) error {
		if err := lockGroups(ctx, tx, provider, true); err != nil {
			return err
		}
		// Quem voltou ao grupo do SCIM, ou está numa ligação que ninguém conferiu, fica.
		tag, err := tx.Exec(ctx, `DELETE FROM team_members m WHERE team_id = $1 AND user_id = `+uuidParam("$2")+` AND ($3 = '' OR from_group = $3 AND NOT EXISTS (
			SELECT 1 FROM login_group_links l JOIN login_groups g ON g.provider = l.provider AND g.source = 'scim'
			WHERE l.provider = $3 AND l.team_id = $1 AND (l.directory_group = '' OR EXISTS (SELECT 1 FROM directory_members i JOIN directory_users d ON d.id = i.member
				WHERE i.group_id = l.directory_group AND d.provider = $3 AND d.deleted_at IS NULL AND d.account_id = m.user_id))))`, teamID, userID, provider)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return cp.ErrNotFound
		}
		// O que foi lido com a conta do time continua dele.
		_, err = tx.Exec(ctx, "UPDATE blueprints SET team_id = NULL WHERE team_id = $1 AND created_by = $2 AND account_team <> $1", teamID, userID)
		if err != nil {
			return err
		}
		return syncTeamRuns(ctx, tx, teamID, userID)
	})
}

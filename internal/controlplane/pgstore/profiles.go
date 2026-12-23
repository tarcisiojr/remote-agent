package pgstore

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	cp "remote-agents/internal/controlplane"
)

// ProfilePolicy devolve as regras da organização para os perfis.
func (s *Store) ProfilePolicy(ctx context.Context) (cp.ProfilePolicy, error) {
	var p *cp.ProfilePolicy
	err := s.pool.QueryRow(ctx, "SELECT profile_policy FROM organization").Scan(&p)
	if err != nil || p == nil {
		return cp.DefaultProfilePolicy, mapErr(err)
	}
	return *p, nil
}

// SetProfilePolicy troca as regras da organização.
func (s *Store) SetProfilePolicy(ctx context.Context, p cp.ProfilePolicy) error {
	return s.changeOne(ctx, "UPDATE organization SET profile_policy = $1", p)
}

// TeamProfilePolicy devolve a escolha do time.
func (s *Store) TeamProfilePolicy(ctx context.Context, teamID string) (cp.TeamProfilePolicy, error) {
	var p *cp.TeamProfilePolicy
	err := s.pool.QueryRow(ctx, "SELECT profile_policy FROM teams WHERE id = $1", teamID).Scan(&p)
	if err != nil || p == nil {
		return cp.DefaultTeamProfilePolicy, mapErr(err)
	}
	return *p, nil
}

// SetTeamProfilePolicy troca a escolha do time.
func (s *Store) SetTeamProfilePolicy(ctx context.Context, teamID string, p cp.TeamProfilePolicy) error {
	return s.changeOne(ctx, "UPDATE teams SET profile_policy = $2 WHERE id = $1", teamID, p)
}

// inProfile escolhe os itens de um perfil; os valores são os de refArgs.
const inProfile = "(i.level = $1 AND coalesce(i.team_id, '') = $2 AND coalesce(i.owner_id::text, '') = $3)"

func refArgs(r cp.ProfileRef) []any { return []any{string(r.Level), r.TeamID, r.OwnerID} }

const profileCols = `i.id, i.level, coalesce(i.team_id, ''), coalesce(i.owner_id::text, ''), i.kind, v.name, v.description, i.enabled, i.required,
	v.commands, v.version, v.hash, v.size, v.author_id, v.saved_at, i.uses`

func scanProfileItem(row pgx.Row, files bool) (cp.ProfileItem, error) {
	var i cp.ProfileItem
	into := []any{
		&i.ID, &i.Level, &i.TeamID, &i.OwnerID, &i.Kind, &i.Name, &i.Description, &i.Enabled, &i.Required,
		&i.Commands, &i.Version, &i.Hash, &i.Size, &i.AuthorID, &i.SavedAt, &i.Uses,
	}
	if files {
		into = append(into, &i.Files)
	}
	return i, mapErr(row.Scan(into...))
}

// ListProfileItems traz os itens dos perfis.
func (s *Store) ListProfileItems(ctx context.Context, refs []cp.ProfileRef, files bool) ([]cp.ProfileItem, error) {
	cols := profileCols
	if files {
		cols += ", v.files"
	}
	out := []cp.ProfileItem{}
	for _, r := range refs {
		rows, err := s.pool.Query(ctx, "SELECT "+cols+` FROM profile_items i JOIN profile_versions v ON v.item_id = i.id AND v.version = i.version
			WHERE `+inProfile+" ORDER BY i.kind, i.name", refArgs(r)...)
		if err != nil {
			return nil, err
		}
		items, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (cp.ProfileItem, error) { return scanProfileItem(row, files) })
		if err != nil {
			return nil, err
		}
		out = append(out, items...)
	}
	return out, nil
}

// GetProfileItem traz o conteúdo da versão; zero é a em vigor.
func (s *Store) GetProfileItem(ctx context.Context, id string, version int) (cp.ProfileItem, error) {
	return scanProfileItem(s.pool.QueryRow(ctx, "SELECT "+profileCols+`, v.files FROM profile_items i JOIN profile_versions v ON v.item_id = i.id
		WHERE i.id = $1 AND v.version = CASE WHEN $2 = 0 THEN i.version ELSE $2 END`, id, version), true)
}

// ProfileVersions traz as versões guardadas, a mais recente primeiro.
func (s *Store) ProfileVersions(ctx context.Context, id string) ([]cp.ProfileVersion, error) {
	rows, err := s.pool.Query(ctx, `SELECT version, name, hash, size, commands, author_id, saved_at FROM profile_versions
		WHERE item_id = $1 ORDER BY version DESC`, id)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[cp.ProfileVersion])
}

// SaveProfileItem cria o item ou grava a versão seguinte dele.
func (s *Store) SaveProfileItem(ctx context.Context, item cp.ProfileItem, limits cp.ProfilePolicy) error {
	return mapErr(s.inTx(ctx, func(tx pgx.Tx) error {
		// Uma gravação por vez em cada perfil: o limite é da soma dos itens.
		key := fmt.Sprintf("perfil:%s:%s:%s", item.Level, item.TeamID, item.OwnerID)
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1, 0))", key); err != nil {
			return err
		}
		if err := checkProfileLimits(ctx, tx, item, limits); err != nil {
			return err
		}
		if err := putProfileItem(ctx, tx, item); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO profile_versions (item_id, version, name, description, commands, hash, size, files, author_id)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)`,
			item.ID, item.Version, item.Name, item.Description, item.Commands, item.Hash, item.Size, item.Files, item.AuthorID); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, "DELETE FROM profile_versions WHERE item_id = $1 AND version <= $2", item.ID, item.Version-cp.KeptProfileVersions)
		return err
	}))
}

func checkProfileLimits(ctx context.Context, tx pgx.Tx, item cp.ProfileItem, limits cp.ProfilePolicy) error {
	if item.Kind == cp.ProfilePlaybook { // não vão às sandboxes: só o número conta
		var others int
		err := tx.QueryRow(ctx, "SELECT count(*) FROM profile_items i WHERE "+inProfile+" AND i.id <> $4 AND i.kind = 'playbook'", append(refArgs(item.ProfileRef), item.ID)...).Scan(&others)
		if err == nil && item.Version == 1 && others >= limits.MaxPlaybooks {
			err = cp.ErrProfileFull
		}
		return err
	}
	var skills, size int
	err := tx.QueryRow(ctx, `SELECT count(*) FILTER (WHERE i.kind = 'skill'), coalesce(sum(v.size), 0)
		FROM profile_items i JOIN profile_versions v ON v.item_id = i.id AND v.version = i.version
		WHERE `+inProfile+" AND i.id <> $4 AND i.kind <> 'playbook'", append(refArgs(item.ProfileRef), item.ID)...).Scan(&skills, &size)
	if err != nil {
		return err
	}
	if item.Kind == cp.ProfileSkill && item.Version == 1 && skills >= limits.MaxSkills || size+item.Size > limits.MaxLevelKB<<10 {
		return cp.ErrProfileFull
	}
	return nil
}

func putProfileItem(ctx context.Context, tx pgx.Tx, item cp.ProfileItem) error {
	if item.Version == 1 {
		_, err := tx.Exec(ctx, `INSERT INTO profile_items (id, level, team_id, owner_id, kind, name, enabled, required, version)
			VALUES ($1, $2, NULLIF($3, ''), NULLIF($4, '')::uuid, $5, $6, $7, $8, 1)`,
			item.ID, string(item.Level), item.TeamID, item.OwnerID, item.Kind, item.Name, item.Enabled, item.Required)
		return err
	}
	tag, err := tx.Exec(ctx, "UPDATE profile_items SET name = $2, version = $3 WHERE id = $1 AND version = $3 - 1", item.ID, item.Name, item.Version)
	if err == nil && tag.RowsAffected() == 0 {
		return cp.ErrProfileStale
	}
	return err
}

// SetProfileItemState liga, desliga e torna obrigatória uma skill.
func (s *Store) SetProfileItemState(ctx context.Context, id string, enabled, required bool) error {
	return s.changeOne(ctx, "UPDATE profile_items SET enabled = $2, required = $3 WHERE id = $1", id, enabled, required)
}

// DeleteProfileItem apaga o item e as versões dele.
func (s *Store) DeleteProfileItem(ctx context.Context, id string) error {
	return s.changeOne(ctx, "DELETE FROM profile_items WHERE id = $1", id)
}

// DismissedProfileItems são as skills que a pessoa dispensou.
func (s *Store) DismissedProfileItems(ctx context.Context, userID string) ([]string, error) {
	rows, err := s.pool.Query(ctx, "SELECT item_id FROM profile_dismissals WHERE user_id::text = $1 ORDER BY item_id", userID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// DismissProfileItem dispensa a skill ou volta a usá-la.
func (s *Store) DismissProfileItem(ctx context.Context, userID, id string, dismissed bool) error {
	sql := "DELETE FROM profile_dismissals WHERE user_id::text = $1 AND item_id = $2"
	if dismissed {
		sql = `INSERT INTO profile_dismissals (user_id, item_id) SELECT u.id, i.id FROM users u, profile_items i
			WHERE u.id::text = $1 AND i.id = $2 ON CONFLICT DO NOTHING`
	}
	_, err := s.pool.Exec(ctx, sql, userID, id)
	return mapErr(err)
}

// SandboxProfile devolve o que a sandbox buscou e aplicou.
func (s *Store) SandboxProfile(ctx context.Context, sandboxID string) (cp.SandboxProfile, error) {
	p := cp.SandboxProfile{SandboxID: sandboxID}
	var applied, failure *time.Time
	err := s.pool.QueryRow(ctx, `SELECT offered_hash, offered_layers, applied_hash, applied_layers, error, applied_at, failure_audited_at, mcp
		FROM sandbox_profiles WHERE sandbox_id = $1`, sandboxID).
		Scan(&p.OfferedHash, &p.OfferedLayers, &p.AppliedHash, &p.AppliedLayers, &p.Error, &applied, &failure, &p.MCP)
	if applied != nil {
		p.AppliedAt = *applied
	}
	if failure != nil {
		p.FailureAuditedAt = *failure
	}
	return p, mapErr(err)
}

// SetSandboxProfile grava o que a sandbox buscou e aplicou.
func (s *Store) SetSandboxProfile(ctx context.Context, p cp.SandboxProfile) error {
	return s.changeOne(ctx, `INSERT INTO sandbox_profiles
		(sandbox_id, offered_hash, offered_layers, applied_hash, applied_layers, error, applied_at, failure_audited_at, mcp)
		SELECT id, $2, $3, $4, $5, $6, $7, $8, $9 FROM sandboxes WHERE id = $1
		ON CONFLICT (sandbox_id) DO UPDATE SET offered_hash = $2, offered_layers = $3, applied_hash = $4, applied_layers = $5, error = $6,
			applied_at = $7, failure_audited_at = $8, mcp = $9`,
		p.SandboxID, p.OfferedHash, orEmpty(p.OfferedLayers), p.AppliedHash, orEmpty(p.AppliedLayers), p.Error, orNull(p.AppliedAt), orNull(p.FailureAuditedAt), p.MCP)
}

func orEmpty(layers []cp.ProfileLayer) []cp.ProfileLayer {
	if layers == nil {
		return []cp.ProfileLayer{}
	}
	return layers
}

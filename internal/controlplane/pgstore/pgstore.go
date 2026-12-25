// Package pgstore implementa controlplane.Store sobre Postgres (pgx).
package pgstore

import (
	"bytes"
	"context"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/ids"
)

//go:embed migrations/*.sql
var migrations embed.FS

// migrationLock é a chave do advisory lock que serializa migrações entre réplicas.
const migrationLock = 7_266_100

// Store é a implementação Postgres.
type Store struct {
	pool *pgxpool.Pool
	// PublicURL é o endereço da interface, para os links dos eventos. Defina-o
	// antes de começar a atender.
	PublicURL string
	// SSOIssuer é o endereço do SSO da instalação, ou vazio se ela não tem um. Também.
	SSOIssuer string
}

var _ cp.Store = (*Store)(nil)

// Open conecta, aplica as migrações pendentes e devolve o Store. É para uma plataforma de
// uma réplica; com reserva, use OpenActive.
func Open(ctx context.Context, url string) (*Store, error) {
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		return nil, fmt.Errorf("conectando ao Postgres: %w", err)
	}
	s, err := openPool(ctx, cfg)
	if err != nil {
		return nil, err
	}
	if err := leaveTurn(ctx, s.pool); err != nil {
		s.Close()
		return nil, fmt.Errorf("registrando que não há reserva: %w", err)
	}
	return s, nil
}

// OpenBeside abre o banco para um comando que roda ao lado da plataforma no ar. Não migra o
// banco nem mexe na vez de quem atende: Open a tomaria, e a plataforma pararia.
func OpenBeside(ctx context.Context, url string) (*Store, error) {
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		return nil, fmt.Errorf("conectando ao Postgres: %w", err)
	}
	cfg.ConnConfig.RuntimeParams["application_name"] = besideApp
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("conectando ao Postgres: %w", err)
	}
	if err := checkCurrent(ctx, pool); err != nil {
		pool.Close()
		return nil, err
	}
	return &Store{pool: pool}, nil
}

// checkCurrent recusa um banco que não está na versão deste código, sem alterá-lo.
func checkCurrent(ctx context.Context, pool *pgxpool.Pool) error {
	known, err := embeddedSums()
	if err != nil {
		return err
	}
	return pgx.BeginTxFunc(ctx, pool, pgx.TxOptions{AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		var migrated bool
		if err := tx.QueryRow(ctx, "SELECT to_regclass('schema_migrations') IS NOT NULL").Scan(&migrated); err != nil {
			return fmt.Errorf("conectando ao Postgres: %w", err)
		}
		applied := map[string]string{}
		if migrated {
			if applied, err = readSums(ctx, tx); err != nil {
				return fmt.Errorf("lendo as migrações do banco: %w", err)
			}
		}
		if err := checkApplied(applied, known); err != nil {
			return err
		}
		if len(applied) < len(known) {
			return errors.New("o banco ainda não está nesta versão da plataforma; rode o comando no control plane que está atendendo")
		}
		return nil
	})
}

func openPool(ctx context.Context, cfg *pgxpool.Config) (*Store, error) {
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("conectando ao Postgres: %w", err)
	}
	if err := migrate(ctx, pool); err != nil {
		pool.Close()
		return nil, err
	}
	return &Store{pool: pool}, nil
}

// Close libera as conexões.
func (s *Store) Close() { s.pool.Close() }

// Ping verifica se o banco responde.
func (s *Store) Ping(ctx context.Context) error { return s.pool.Ping(ctx) }

// migrate leva o banco à versão deste código. Antes de aplicar o que falta, ela
// recusa um banco que o código não conhece; a transação deixa tudo como estava.
func migrate(ctx context.Context, pool *pgxpool.Pool) error {
	return pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1)", migrationLock); err != nil {
			return err
		}
		known, err := embeddedSums()
		if err != nil {
			return err
		}
		applied, err := appliedSums(ctx, tx)
		if err != nil {
			return fmt.Errorf("lendo as migrações do banco: %w", err)
		}
		if err := checkApplied(applied, known); err != nil {
			return err
		}
		for _, name := range slices.Sorted(maps.Keys(known)) {
			sum, done := applied[name]
			if !done {
				if err := applyMigration(ctx, tx, name); err != nil {
					return fmt.Errorf("migração %s: %w", name, err)
				}
			}
			if sum == "" { // recém-aplicada, ou de antes de a soma existir
				if _, err := tx.Exec(ctx, "UPDATE schema_migrations SET sha256 = $2 WHERE name = $1", name, known[name]); err != nil {
					return fmt.Errorf("soma da migração %s: %w", name, err)
				}
			}
		}
		return nil
	})
}

// embeddedSums devolve a soma de cada migração deste código.
func embeddedSums() (map[string]string, error) {
	names, err := fs.Glob(migrations, "migrations/*.sql")
	if err != nil {
		return nil, err
	}
	sums := make(map[string]string, len(names))
	for _, name := range names {
		sql, err := migrations.ReadFile(name)
		if err != nil {
			return nil, err
		}
		sums[name] = migrationSum(sql)
	}
	return sums, nil
}

// migrationSum ignora o fim de linha: o Git pode trocá-lo num checkout do Windows.
func migrationSum(sql []byte) string {
	sum := sha256.Sum256(bytes.ReplaceAll(sql, []byte("\r\n"), []byte("\n")))
	return hex.EncodeToString(sum[:])
}

// appliedSums devolve a soma de cada migração do banco, vazia nas que foram
// aplicadas antes de a coluna existir. Cria a tabela e a coluna se faltarem.
func appliedSums(ctx context.Context, tx pgx.Tx) (map[string]string, error) {
	if _, err := tx.Exec(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (
		name text PRIMARY KEY, applied_at timestamptz NOT NULL DEFAULT now(), sha256 text)`); err != nil {
		return nil, err
	}
	var hasSum bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_attribute
		WHERE attrelid = 'schema_migrations'::regclass AND attname = 'sha256' AND NOT attisdropped)`).Scan(&hasSum); err != nil {
		return nil, err
	}
	// Mesmo com IF NOT EXISTS, o ALTER TABLE esperaria um pg_dump em andamento:
	// só roda quando a coluna falta.
	if !hasSum {
		if _, err := tx.Exec(ctx, "ALTER TABLE schema_migrations ADD COLUMN sha256 text"); err != nil {
			return nil, err
		}
	}
	return readSums(ctx, tx)
}

// readSums só lê: a coluna da soma pode não existir num banco de uma versão antiga.
func readSums(ctx context.Context, tx pgx.Tx) (map[string]string, error) {
	rows, err := tx.Query(ctx, "SELECT name, coalesce(to_jsonb(m)->>'sha256', '') FROM schema_migrations m")
	if err != nil {
		return nil, err
	}
	sums := map[string]string{}
	var name, sum string
	_, err = pgx.ForEachRow(rows, []any{&name, &sum}, func() error {
		sums[name] = sum
		return nil
	})
	return sums, err
}

// checkApplied recusa um banco com migração que este código não tem, ou que tem
// com outro conteúdo.
func checkApplied(applied, known map[string]string) error {
	var unknown, changed []string
	for _, name := range slices.Sorted(maps.Keys(applied)) {
		sum, ok := known[name]
		switch {
		case !ok:
			unknown = append(unknown, name)
		case applied[name] != "" && applied[name] != sum:
			changed = append(changed, name)
		}
	}
	if len(unknown) > 0 {
		return fmt.Errorf("o banco foi migrado por outra versão da plataforma, provavelmente mais nova: "+
			"a última migração dele é %s, a desta versão é %s, e esta não conhece %s. O banco não foi alterado. "+
			"Use a versão que o migrou, ou restaure o backup de antes da atualização: veja docs/operations/versoes.md",
			slices.Max(slices.Collect(maps.Keys(applied))), slices.Max(slices.Collect(maps.Keys(known))), strings.Join(unknown, ", "))
	}
	if len(changed) > 0 {
		return fmt.Errorf("o conteúdo de %s mudou depois de aplicado neste banco, que pode não ter o que este código espera. "+
			"O banco não foi alterado. Use uma versão publicada da plataforma, sem mudanças nas migrações: veja docs/operations/versoes.md",
			strings.Join(changed, ", "))
	}
	return nil
}

func applyMigration(ctx context.Context, tx pgx.Tx, name string) error {
	sql, err := migrations.ReadFile(name)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, string(sql)); err != nil {
		return err
	}
	_, err = tx.Exec(ctx, "INSERT INTO schema_migrations (name) VALUES ($1)", name)
	return err
}

// deadlockTries é quantas vezes uma mudança é tentada se cair num impasse.
const deadlockTries = 5

// retryDeadlock repete o que o banco desfez por um impasse (40P01). Sair de um
// time, ou apagá-lo, trava os recursos dele pelas chaves estrangeiras, em ordem
// que não é a de quem muda um recurso: o banco desfaz um dos dois, e ele recomeça.
func retryDeadlock(op func() error) error {
	var err error
	for range deadlockTries {
		err = op()
		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) || pgErr.SQLState() != "40P01" {
			return err
		}
	}
	return err
}

// inTx roda fn numa transação; fn pode rodar mais de uma vez (retryDeadlock).
func (s *Store) inTx(ctx context.Context, fn func(pgx.Tx) error) error {
	return retryDeadlock(func() error { return pgx.BeginFunc(ctx, s.pool, fn) })
}

// mapErr traduz erros do Postgres em erros de domínio.
func mapErr(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return cp.ErrNotFound
	}
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) {
		return err
	}
	switch {
	case pgErr.SQLState() == "23505":
		return cp.ErrConflict
	case pgErr.SQLState() == "23503" && strings.HasSuffix(pgErr.ConstraintName, "_time"):
		return cp.ErrNotInTeam // a pessoa saiu do time enquanto o recurso era criado
	}
	return err
}

// hashToken guarda só o hash do token de sessão: um vazamento do banco não
// permite sequestrar sessões.
func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

const userCols = `id::text, subject, email, name, role, created_at, external_role, admin_group, disabled, blocked_by_admin, blocked_by_provider, must_change_password, last_login_at,
	EXISTS (SELECT 1 FROM second_factors f WHERE f.user_id = users.id AND f.confirmed_at IS NOT NULL),
	(SELECT coalesce(jsonb_agg(jsonb_build_object('teamId', t.id, 'name', t.name, 'role', m.role, 'fromGroup', m.from_group, 'org', o.policy, 'team', t.policy) ORDER BY lower(t.name)), '[]')
	 FROM team_members m JOIN teams t ON t.id = m.team_id CROSS JOIN organization o WHERE m.user_id = users.id)`

func scanUser(row pgx.Row) (cp.User, error) {
	var u cp.User
	var role string
	var login *time.Time
	err := row.Scan(&u.ID, &u.Subject, &u.Email, &u.Name, &role, &u.CreatedAt, &u.ExternalRole, &u.AdminGroup, &u.Disabled, &u.BlockedByAdmin, &u.BlockedByProvider, &u.MustChangePassword, &login, &u.SecondFactor, &u.Teams)
	u.Role = cp.Role(role)
	if login != nil {
		u.LastLoginAt = *login
	}
	return u, mapErr(err)
}

// byGroup diz que um grupo do SCIM responde pelo papel de administrador da pessoa: o token não o
// tira. $7 é o provedor cujo grupo a promoveu, se cp.LoginGroups.GivesAdmin.
const byGroup = `users.role = 'admin' AND users.admin_group <> '' AND users.admin_group = $7`

func (s *Store) UpsertUser(ctx context.Context, u cp.User) (out cp.User, err error) {
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		giver := ""
		if err := tx.QueryRow(ctx, "SELECT coalesce((SELECT admin_group FROM users WHERE subject = $1), '')", u.Subject).Scan(&giver); err != nil {
			return err
		}
		if giver != "" {
			rules, err := s.loginGroups(ctx, tx, giver)
			if err != nil {
				return err
			}
			if !rules.GivesAdmin() {
				giver = ""
			}
		}
		last := ""
		if u.Role != "" && u.Role != cp.RoleAdmin {
			admins, err := lockAdmins(ctx, tx)
			if err != nil {
				return err
			}
			if len(admins) == 1 {
				last = admins[0]
			}
		}
		var login *time.Time
		if !u.LastLoginAt.IsZero() {
			login = &u.LastLoginAt
		}
		out, err = scanUser(tx.QueryRow(ctx, `
			INSERT INTO users (subject, email, name, role, external_role, last_login_at) VALUES ($1, $2, $3, CASE WHEN $4 = '' THEN 'dev' ELSE $4 END, $4 <> '', $6)
			ON CONFLICT (subject) DO UPDATE SET email = EXCLUDED.email, name = EXCLUDED.name, external_role = EXCLUDED.external_role OR `+byGroup+`,
				last_login_at = coalesce(EXCLUDED.last_login_at, users.last_login_at),
				role = CASE WHEN $4 = '' OR users.id::text = $5 OR `+byGroup+` THEN users.role ELSE $4 END,
				admin_group = CASE WHEN $4 = '' OR users.id::text = $5 OR `+byGroup+` THEN users.admin_group ELSE '' END
			RETURNING `+userCols, u.Subject, u.Email, u.Name, string(u.Role), last, login, giver))
		return err
	})
	return out, err
}

func (s *Store) GetUser(ctx context.Context, id string) (cp.User, error) {
	return scanUser(s.pool.QueryRow(ctx, "SELECT "+userCols+" FROM users WHERE id = "+uuidParam("$1"), id))
}

// uuidParam compara um id que veio como texto sem deixar de usar o índice. O de outro formato
// vira nulo: não é de ninguém, e não é um erro do banco.
func uuidParam(n string) string {
	return "CASE WHEN " + n + "::text ~ '^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$' THEN " + n + "::text::uuid END"
}

const sandboxCols = `id, owner_id::text, title, title_by_user, blueprint, repo_url, branch, save_wip, state, provider_ref, last_error, created_at, updated_at, pool, coalesce(team_id, ''), origin_team, connection_id,
	size, pinned, keep_on_until, keep_on_since, suspended_at, work, agreed_keep, delete_at, notice_at, notice_sent, origin_task, account_team, docker, cpus, memory_mb, image_digest, network_limit, network_limit_exact, browser, own_variables, freed_variables,
	web_editor_cpus, web_editor_memory_mb`

func scanSandbox(row pgx.Row) (cp.Sandbox, error) {
	var sb cp.Sandbox
	var state, work string
	err := row.Scan(&sb.ID, &sb.OwnerID, &sb.Title, &sb.TitleByUser, &sb.Blueprint, &sb.RepoURL, &sb.Branch, &sb.SaveWIP, &state,
		&sb.ProviderRef, &sb.LastError, &sb.CreatedAt, &sb.UpdatedAt, &sb.Pool, &sb.TeamID, &sb.OriginTeam, &sb.ConnectionID,
		&sb.Size, &sb.Pinned, &sb.KeepOnUntil, &sb.KeepOnSince, &sb.SuspendedAt, &work, &sb.AgreedKeep, &sb.DeleteAt, &sb.NoticeAt, &sb.NoticeSent, &sb.OriginTask, &sb.AccountTeam, &sb.Docker, &sb.CPUs, &sb.MemoryMB, &sb.ImageDigest, &sb.NetworkLimit, &sb.NetworkLimitExact, &sb.Browser, &sb.OwnVariables, &sb.FreedVariables,
		&sb.WebEditorCPUs, &sb.WebEditorMemoryMB)
	sb.State, sb.Work = cp.SandboxState(state), cp.WorkState(work)
	return sb, mapErr(err)
}

func (s *Store) CreateSandbox(ctx context.Context, sb cp.Sandbox, quota cp.Quota) error {
	return s.inTx(ctx, func(tx pgx.Tx) error { return s.createSandbox(ctx, tx, sb, quota) })
}

// createSandbox confere a cota e grava a sandbox, na transação de quem chama.
func (s *Store) createSandbox(ctx context.Context, tx pgx.Tx, sb cp.Sandbox, quota cp.Quota) error {
	if quota != (cp.Quota{}) {
		if err := lockOwner(ctx, tx, sb.OwnerID); err != nil {
			return err
		}
		if err := checkQuota(ctx, tx, sb.OwnerID, quota); err != nil {
			return err
		}
	}
	if err := checkTeamQuota(ctx, tx, sb.TeamID, quota); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `
	INSERT INTO sandboxes (id, owner_id, blueprint, repo_url, branch, save_wip, state, provider_ref, last_error, title, title_by_user, pool, team_id, origin_team, connection_id, size, pinned, suspended_at, keep_on_until, keep_on_since, origin_task, account_team, docker, cpus, memory_mb, image_digest, network_limit, network_limit_exact, browser, own_variables, freed_variables)
	VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, NULLIF($13, ''), $14, $15, $16, $17, $18, $19, $20, $21, $22, $23, $24, $25, $26, $27, $28, $29, $30, COALESCE($31::text[], '{}'))`,
		sb.ID, sb.OwnerID, sb.Blueprint, sb.RepoURL, sb.Branch, sb.SaveWIP, string(sb.State), sb.ProviderRef, sb.LastError, sb.Title, sb.TitleByUser, sb.Pool, sb.TeamID, sb.OriginTeam, sb.ConnectionID, sb.Size, sb.Pinned, sb.SuspendedAt, sb.KeepOnUntil, sb.KeepOnSince, sb.OriginTask, sb.AccountTeam, sb.Docker, sb.CPUs, sb.MemoryMB, sb.ImageDigest, sb.NetworkLimit, sb.NetworkLimitExact, sb.Browser, sb.OwnVariables, sb.FreedVariables)
	if err != nil {
		return mapErr(err)
	}
	if err := syncRun(ctx, tx, sb); err != nil {
		return err
	}
	return s.emit(ctx, tx, cp.SandboxFacts(nil, &sb))
}

func (s *Store) ClaimWarmSandbox(ctx context.Context, pool, blueprint, connectionID string, running int) (sb cp.Sandbox, err error) {
	err = s.inTx(ctx, func(tx pgx.Tx) (err error) {
		var owner, team string
		if err := tx.QueryRow(ctx, "SELECT owner_id::text, coalesce(team_id, '') FROM sandboxes WHERE pool = $1 AND pool <> '' LIMIT 1", pool).Scan(&owner, &team); err != nil {
			return mapErr(err)
		}
		if err := checkTurnOn(ctx, tx, owner, team, running); err != nil {
			return err
		}
		// SKIP LOCKED: duas tarefas ao mesmo tempo pegam reservas diferentes.
		sb, err = scanSandbox(tx.QueryRow(ctx, `
			UPDATE sandboxes SET pool = '', updated_at = now() WHERE id = (
				SELECT id FROM sandboxes WHERE pool = $1 AND pool <> '' AND blueprint = $2 AND connection_id = $3 AND state IN ('running', 'suspended')
				AND NOT EXISTS (SELECT 1 FROM triggers t WHERE t.id = pool AND coalesce(t.team_id, '') <> coalesce(sandboxes.team_id, ''))
				ORDER BY created_at, id LIMIT 1 FOR UPDATE SKIP LOCKED)
			RETURNING `+sandboxCols, pool, blueprint, connectionID))
		if err != nil {
			return err
		}
		if err := syncRun(ctx, tx, sb); err != nil {
			return err
		}
		reserve := sb
		reserve.Pool = pool
		return s.emit(ctx, tx, cp.SandboxFacts(&reserve, &sb))
	})
	return sb, err
}

func (s *Store) SetSandboxTitle(ctx context.Context, id, title string, byUser bool) error {
	return s.changeOne(ctx, "UPDATE sandboxes SET title = $2, title_by_user = $3 WHERE id = $1", id, title, byUser)
}

func (s *Store) GetSandbox(ctx context.Context, id string) (cp.Sandbox, error) {
	return scanSandbox(s.pool.QueryRow(ctx, "SELECT "+sandboxCols+" FROM sandboxes WHERE id = $1", id))
}

func (s *Store) ListSandboxes(ctx context.Context, reach cp.Reach) ([]cp.Sandbox, error) {
	rows, err := s.pool.Query(ctx, "SELECT "+sandboxCols+" FROM sandboxes WHERE "+withinReach+" ORDER BY created_at, id", reachArgs(reach)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []cp.Sandbox{}
	for rows.Next() {
		sb, err := scanSandbox(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, sb)
	}
	return out, rows.Err()
}

func (s *Store) UpdateSandbox(ctx context.Context, id string, from, to cp.SandboxState, providerRef, lastError string) error {
	return s.inTx(ctx, func(tx pgx.Tx) error { return s.changeState(ctx, tx, id, from, to, providerRef, lastError) })
}

func (s *Store) DeleteSandbox(ctx context.Context, id string) error {
	return s.inTx(ctx, func(tx pgx.Tx) error {
		last, err := scanSandbox(tx.QueryRow(ctx, "DELETE FROM sandboxes WHERE id = $1 RETURNING "+sandboxCols, id))
		if err != nil {
			return err
		}
		if err := keepTeam(ctx, tx, id, last.TeamID); err != nil {
			return err
		}
		if err := dropUsage(ctx, tx, id); err != nil {
			return err
		}
		return s.emit(ctx, tx, cp.SandboxFacts(&last, nil))
	})
}

func (s *Store) CreateBlueprint(ctx context.Context, b cp.Blueprint) error {
	return s.inTx(ctx, func(tx pgx.Tx) error {
		if b.TeamID != "" {
			// Quem está saindo do time espera a trava, e então leva este também.
			var in bool
			err := tx.QueryRow(ctx, "SELECT true FROM team_members WHERE team_id = $1 AND user_id::text = $2 FOR SHARE", b.TeamID, b.CreatedBy).Scan(&in)
			if errors.Is(err, pgx.ErrNoRows) {
				return cp.ErrNotInTeam
			}
			if err != nil {
				return err
			}
		}
		_, err := tx.Exec(ctx, `
			INSERT INTO blueprints (id, name, description, image, session_init, context, setup, memory_mb, template_volume, source, created_by, docker, cpus, disk_gb, private, repo, team_id, origin_team, size, account_team, digest, signature, adoptable, checks, browser)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, NULLIF($17, ''), $18, $19, $20, $21, $22, $23, coalesce($24::text[], '{}'), $25)`,
			b.ID, b.Name, b.Description, b.Image, b.SessionInit, b.Context, b.Setup, b.MemoryMB, b.TemplateVolume, b.Source, b.CreatedBy, b.Docker, b.CPUs, b.DiskGB, b.Private, b.Repo, b.TeamID, b.OriginTeam, b.Size, b.AccountTeam, b.Proof.Digest, b.Proof.Signature, b.Proof.Adoptable, b.Checks, b.Browser)
		if err != nil {
			return mapErr(err)
		}
		return createNetworkList(ctx, tx, b)
	})
}

func (s *Store) ListBlueprints(ctx context.Context) ([]cp.Blueprint, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, name, description, image, session_init, context, setup, memory_mb,
		template_volume, source, created_by, created_at, docker, cpus, disk_gb, private, repo, coalesce(team_id, ''), origin_team, size, account_team, digest, signature, adoptable, checks, browser FROM blueprints ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []cp.Blueprint{}
	for rows.Next() {
		var b cp.Blueprint
		if err := rows.Scan(&b.ID, &b.Name, &b.Description, &b.Image, &b.SessionInit, &b.Context, &b.Setup, &b.MemoryMB,
			&b.TemplateVolume, &b.Source, &b.CreatedBy, &b.CreatedAt, &b.Docker, &b.CPUs, &b.DiskGB, &b.Private, &b.Repo, &b.TeamID, &b.OriginTeam, &b.Size, &b.AccountTeam, &b.Proof.Digest, &b.Proof.Signature, &b.Proof.Adoptable, &b.Checks, &b.Browser); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

// RepoBlueprint é o blueprint do modo automático no repositório da pessoa.
func (s *Store) RepoBlueprint(ctx context.Context, ownerID, repo string) (string, error) {
	var id string
	err := s.pool.QueryRow(ctx, "SELECT blueprint_id FROM repo_blueprints WHERE owner_id::text = $1 AND repo = $2", ownerID, repo).Scan(&id)
	return id, mapErr(err)
}

// SetRepoBlueprint troca o blueprint do modo automático no repositório.
func (s *Store) SetRepoBlueprint(ctx context.Context, ownerID, repo, blueprintID string) error {
	_, err := s.pool.Exec(ctx, `INSERT INTO repo_blueprints (owner_id, repo, blueprint_id) VALUES ($1, $2, $3)
		ON CONFLICT (owner_id, repo) DO UPDATE SET blueprint_id = $3, updated_at = now()`, ownerID, repo, blueprintID)
	return mapErr(err)
}

// ListRepoBases devolve as bases de repositório, da mais nova para a mais antiga.
func (s *Store) ListRepoBases(ctx context.Context) ([]cp.RepoBase, error) {
	rows, err := s.pool.Query(ctx, "SELECT volume, owner_id::text, repo, blueprint_id, created_at, used_at, team_connection_id FROM repo_bases ORDER BY created_at DESC, volume")
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[cp.RepoBase])
}

// SaveRepoBase cria a base ou atualiza o uso dela.
func (s *Store) SaveRepoBase(ctx context.Context, b cp.RepoBase) error {
	_, err := s.pool.Exec(ctx, `INSERT INTO repo_bases (volume, owner_id, repo, blueprint_id, created_at, used_at, team_connection_id) VALUES ($1, $2, $3, $4, $5, $6, $7)
		ON CONFLICT (volume) DO UPDATE SET used_at = $6`, b.Volume, b.OwnerID, b.Repo, b.BlueprintID, b.CreatedAt, b.UsedAt, b.TeamConnectionID)
	return mapErr(err)
}

// DeleteRepoBase esquece uma base; o volume é de quem chama.
func (s *Store) DeleteRepoBase(ctx context.Context, volume string) error {
	_, err := s.pool.Exec(ctx, "DELETE FROM repo_bases WHERE volume = $1", volume)
	return err
}

func (s *Store) AppendAudit(ctx context.Context, e cp.AuditEntry) error {
	return s.inTx(ctx, func(tx pgx.Tx) error { return s.appendAudit(ctx, tx, e) })
}

// appendAudit grava o registro e o evento dele, para os webhooks que levam a
// auditoria para fora.
func (s *Store) appendAudit(ctx context.Context, tx pgx.Tx, e cp.AuditEntry) error {
	e.ID = ids.New("aud-")
	err := tx.QueryRow(ctx, "INSERT INTO audit_log (actor_id, actor, action, target, detail, public_id, token_id, token_name) VALUES ($1, $2, $3, $4, $5, $6, $7, $8) RETURNING at",
		e.ActorID, e.Actor, e.Action, e.Target, e.Detail, e.ID, e.TokenID, e.TokenName).Scan(&e.At)
	if err != nil {
		return err
	}
	return s.emitOne(ctx, tx, cp.AuditFact(e))
}

// audit lista a auditoria. rest é o resto da consulta, sem valores de fora.
func (s *Store) audit(ctx context.Context, rest string, args ...any) ([]cp.AuditEntry, error) {
	rows, err := s.pool.Query(ctx, "SELECT public_id, at, actor_id, actor, action, target, detail, token_id, token_name FROM audit_log WHERE "+rest, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []cp.AuditEntry{}
	for rows.Next() {
		var e cp.AuditEntry
		if err := rows.Scan(&e.ID, &e.At, &e.ActorID, &e.Actor, &e.Action, &e.Target, &e.Detail, &e.TokenID, &e.TokenName); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

func (s *Store) CreateTrigger(ctx context.Context, t cp.Trigger) error {
	own, err := t.OwnVariables.Clean()
	if err != nil {
		return err
	}
	_, err = s.pool.Exec(ctx, `
		INSERT INTO triggers (id, provider, owner_id, repo_url, label, blueprint, permission_mode, secret_hash, allowed_users, instructions, name, listen, mention, cron, time_zone, next_run_at, agent, team_id, connection_id, review, fix, wait_days, prints, own_variables, playbook)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, COALESCE($9::text[], '{}'), $10, $11, COALESCE(NULLIF($12, ''), 'task'), $13, $14, $15, $16, $17, NULLIF($18, ''), $19, $20, $21, $22, $23, $24, $25)`,
		t.ID, t.Provider, t.OwnerID, t.RepoURL, t.Label, t.Blueprint, t.PermissionMode, t.SecretHash, t.AllowedUsers, t.Instructions, t.Name, t.Listen, t.Mention, t.Cron, t.TimeZone, t.NextRunAt, t.Agent, t.TeamID, t.ConnectionID, t.Review, t.Fix, cp.WaitDaysOr(t.WaitDays), t.Prints, own, t.Playbook)
	return mapErr(err)
}

const triggerCols = "id, provider, owner_id::text, repo_url, label, blueprint, permission_mode, secret_hash, allowed_users, instructions, created_at, name, last_event, last_event_at, listen, mention, cron, time_zone, next_run_at, agent, warm, coalesce(team_id, ''), connection_id, secret_drawn, flow, flow_error, review, fix, wait_days, turn_at, prints, own_variables, playbook"

func scanTrigger(row pgx.Row) (cp.Trigger, error) {
	var t cp.Trigger
	err := row.Scan(&t.ID, &t.Provider, &t.OwnerID, &t.RepoURL, &t.Label, &t.Blueprint, &t.PermissionMode, &t.SecretHash, &t.AllowedUsers, &t.Instructions, &t.CreatedAt,
		&t.Name, &t.LastEvent, &t.LastEventAt, &t.Listen, &t.Mention, &t.Cron, &t.TimeZone, &t.NextRunAt, &t.Agent, &t.Warm, &t.TeamID, &t.ConnectionID, &t.SecretDrawn, &t.Flow, &t.FlowError, &t.Review, &t.Fix, &t.WaitDays, &t.TurnAt, &t.Prints, &t.OwnVariables, &t.Playbook)
	return t, mapErr(err)
}

func (s *Store) GetTrigger(ctx context.Context, id string) (cp.Trigger, error) {
	return scanTrigger(s.pool.QueryRow(ctx, "SELECT "+triggerCols+" FROM triggers WHERE id = $1", id))
}

func (s *Store) ListTriggers(ctx context.Context, reach cp.Reach) ([]cp.Trigger, error) {
	return s.triggers(ctx, withinReach, reachArgs(reach)...)
}

func (s *Store) DueSchedules(ctx context.Context, now time.Time) ([]cp.Trigger, error) {
	return s.triggers(ctx, "next_run_at <= $1", now)
}

func (s *Store) AdvanceSchedule(ctx context.Context, id string, from, to time.Time) (bool, error) {
	tag, err := s.pool.Exec(ctx, "UPDATE triggers SET next_run_at = $3 WHERE id = $1 AND next_run_at = $2", id, from, to)
	return tag.RowsAffected() == 1, err
}

func (s *Store) UpdateSchedule(ctx context.Context, old, t cp.Trigger) error {
	pin, version := pinOf(old)
	return s.inTx(ctx, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE triggers SET name = $2, repo_url = $3, blueprint = $4, permission_mode = $5, instructions = $6,
			cron = $7, time_zone = $8, next_run_at = $9, agent = $10, team_id = NULLIF($11, ''), connection_id = $16, playbook = $18
			WHERE id = $1 AND repo_url = $12 AND blueprint = $13 AND permission_mode = $14 AND coalesce(team_id, '') = $15 AND connection_id = $17 AND `+fmt.Sprintf(samePlaybook, 19, 20),
			t.ID, t.Name, t.RepoURL, t.Blueprint, t.PermissionMode, t.Instructions, t.Cron, t.TimeZone, t.NextRunAt, t.Agent, t.TeamID,
			old.RepoURL, old.Blueprint, old.PermissionMode, old.TeamID, t.ConnectionID, old.ConnectionID, t.Playbook, pin, version)
		if err != nil {
			return mapErr(err)
		}
		if err := s.changedFrom(ctx, tx, tag.RowsAffected(), "triggers", t.ID); err != nil {
			return err
		}
		if t.ConnectionID != old.ConnectionID {
			if err := followConnection(ctx, tx, t.ID, old.ConnectionID, t.ConnectionID); err != nil {
				return err
			}
		}
		var chosen *cp.VariableChoice
		if old.OwnVariables.Changes(t.OwnVariables) {
			chosen = &t.OwnVariables
		}
		if err := followTrigger(ctx, tx, t.ID, chosen); err != nil {
			return err
		}
		if t.TeamID == old.TeamID {
			return nil
		}
		rows, err := tx.Query(ctx, `UPDATE sandboxes s SET team_id = NULLIF($2, '') FROM tasks k
			WHERE k.trigger_id = $1 AND k.sandbox_id = s.id AND k.owner_id = s.owner_id RETURNING s.id`, t.ID, t.TeamID)
		if err != nil {
			return mapErr(err)
		}
		moved, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			return mapErr(err)
		}
		return syncRuns(ctx, tx, moved)
	})
}

// triggers lista os gatilhos; where é sempre um texto fixo.
func (s *Store) triggers(ctx context.Context, where string, args ...any) ([]cp.Trigger, error) {
	rows, err := s.pool.Query(ctx, "SELECT "+triggerCols+" FROM triggers WHERE "+where+" ORDER BY id", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []cp.Trigger{}
	for rows.Next() {
		t, err := scanTrigger(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (s *Store) SetTriggerUsers(ctx context.Context, id string, users []string) error {
	return s.changeOne(ctx, "UPDATE triggers SET allowed_users = $2 WHERE id = $1", id, users)
}

func (s *Store) SetTriggerListen(ctx context.Context, id, listen, mention string) error {
	return s.changeOne(ctx, "UPDATE triggers SET listen = $2, mention = $3 WHERE id = $1", id, listen, mention)
}

func (s *Store) SetTriggerAgent(ctx context.Context, id, agent string) error {
	return s.changeOne(ctx, "UPDATE triggers SET agent = $2 WHERE id = $1", id, agent)
}

// SetTriggerWaitDays muda o prazo da fila.
func (s *Store) SetTriggerWaitDays(ctx context.Context, id string, days int) error {
	return s.changeOne(ctx, "UPDATE triggers SET wait_days = $2 WHERE id = $1", id, days)
}

func (s *Store) SetTriggerWarm(ctx context.Context, id string, warm int) error {
	return s.changeOne(ctx, "UPDATE triggers SET warm = $2 WHERE id = $1", id, warm)
}

func (s *Store) SetTriggerEvent(ctx context.Context, id, result string) error {
	return s.changeOne(ctx, "UPDATE triggers SET last_event = $2, last_event_at = now() WHERE id = $1", id, result)
}

func (s *Store) MarkSecretDrawn(ctx context.Context, id string) error {
	return s.changeOne(ctx, "UPDATE triggers SET secret_drawn = true WHERE id = $1", id)
}

func (s *Store) DeleteTrigger(ctx context.Context, id string) error {
	return s.inTx(ctx, func(tx pgx.Tx) error {
		if err := stopTasks(ctx, tx, id); err != nil {
			return err
		}
		var teamID string
		if err := tx.QueryRow(ctx, "DELETE FROM triggers WHERE id = $1 RETURNING coalesce(team_id, '')", id).Scan(&teamID); err != nil {
			return mapErr(err)
		}
		return keepTeam(ctx, tx, id, teamID)
	})
}

const taskCols = `id, trigger_id, owner_id::text, sandbox_id, session, project, issue_iid, issue_url, title,
	branch, state, detail, created_at, updated_at, event_key, pending, requested_by, budget_told,
	waiting_since, wait_reason, asked_at, asked_how, issue_sum, restored`

func scanTask(row pgx.Row) (cp.Task, error) {
	var t cp.Task
	err := row.Scan(&t.ID, &t.TriggerID, &t.OwnerID, &t.SandboxID, &t.Session, &t.Project, &t.IssueIID, &t.IssueURL,
		&t.Title, &t.Branch, &t.State, &t.Detail, &t.CreatedAt, &t.UpdatedAt, &t.EventKey, &t.Pending, &t.RequestedBy, &t.BudgetTold,
		&t.Since, &t.Reason, &t.AskedAt, &t.How, &t.IssueSum, &t.Restored)
	return t, mapErr(err)
}

// linkSandbox guarda na sandbox a tarefa que a abriu. A que falhou pode já ter
// sido apagada.
func linkSandbox(ctx context.Context, tx pgx.Tx, sandboxID, taskID string) error {
	if sandboxID == "" {
		return nil
	}
	if err := followLink(ctx, tx, sandboxID, taskID); err != nil {
		return err
	}
	sb, err := scanSandbox(tx.QueryRow(ctx, "UPDATE sandboxes SET origin_task = $2 WHERE id = $1 RETURNING "+sandboxCols, sandboxID, taskID))
	if errors.Is(err, cp.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	return syncRun(ctx, tx, sb)
}

func (s *Store) CreateTask(ctx context.Context, t cp.Task) error {
	return s.inTx(ctx, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `
			INSERT INTO tasks (id, trigger_id, owner_id, sandbox_id, session, project, issue_iid, issue_url, title, branch, state, detail, event_key, requested_by, asked_at, asked_how, issue_sum)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, coalesce($17, now()), $15, $16)`,
			t.ID, t.TriggerID, t.OwnerID, t.SandboxID, t.Session, t.Project, t.IssueIID, t.IssueURL, t.Title, t.Branch, t.State, t.Detail, t.EventKey, t.RequestedBy, t.How, t.IssueSum, t.AskedAt)
		if err != nil {
			return mapErr(err)
		}
		if err := linkSandbox(ctx, tx, t.SandboxID, t.ID); err != nil {
			return err
		}
		if err := countTask(ctx, tx, t.ID); err != nil {
			return err
		}
		return s.emit(ctx, tx, cp.TaskFacts("", t))
	})
}

func (s *Store) UpdateTask(ctx context.Context, id, sandboxID, session, state, detail string) error {
	return s.inTx(ctx, func(tx pgx.Tx) error {
		var before string
		if err := tx.QueryRow(ctx, "SELECT state FROM tasks WHERE id = $1 FOR UPDATE", id).Scan(&before); err != nil {
			return mapErr(err)
		}
		t, err := scanTask(tx.QueryRow(ctx, `
			UPDATE tasks SET state = $4, detail = $5, updated_at = now(),
			       sandbox_id = CASE WHEN $2 = '' THEN sandbox_id ELSE $2 END,
			       session = CASE WHEN $3 = '' THEN session ELSE $3 END,
			       pending = CASE WHEN $4 IN ('starting', 'waiting') THEN pending ELSE '' END,
			       waiting_since = CASE WHEN $4 IN ('starting', 'waiting') THEN waiting_since END,
			       budget_told = CASE WHEN $4 IN ('starting', 'waiting') THEN budget_told END,
			       restored = restored AND $4 IN ('starting', 'waiting')
			WHERE id = $1 RETURNING `+taskCols, id, sandboxID, session, state, detail))
		if err != nil {
			return err
		}
		if err := linkSandbox(ctx, tx, sandboxID, id); err != nil {
			return err
		}
		if err := setTaskUsage(ctx, tx, id, state); err != nil {
			return err
		}
		return s.emit(ctx, tx, cp.TaskFacts(before, t))
	})
}

func (s *Store) SetTaskAsk(ctx context.Context, id string, ask cp.TaskAsk) error {
	return s.changeOne(ctx, `UPDATE tasks SET requested_by = $2,
		asked_at = CASE WHEN state = 'waiting' THEN greatest(asked_at, coalesce($5, now())) ELSE coalesce($5, now()) END,
		asked_how = CASE WHEN state = 'waiting' THEN asked_how ELSE $3 END,
		issue_sum = CASE WHEN state = 'waiting' THEN issue_sum ELSE $4 END WHERE id = $1`, id, ask.By, ask.How, ask.IssueSum, orNull(ask.At))
}

func (s *Store) TaskRequester(ctx context.Context, id string) (string, error) {
	var by string
	err := s.pool.QueryRow(ctx, "SELECT requested_by FROM tasks WHERE id = $1", id).Scan(&by)
	return by, mapErr(err)
}

// GetTask devolve uma tarefa.
func (s *Store) GetTask(ctx context.Context, id string) (cp.Task, error) {
	return scanTask(s.pool.QueryRow(ctx, "SELECT "+taskCols+" FROM tasks WHERE id = $1", id))
}

func (s *Store) FindTaskByBranch(ctx context.Context, triggerID, branch string) (cp.Task, error) {
	return scanTask(s.pool.QueryRow(ctx, "SELECT "+taskCols+" FROM tasks WHERE trigger_id = $1 AND branch = $2", triggerID, branch))
}

func (s *Store) FindTaskByIssue(ctx context.Context, triggerID string, iid int) (cp.Task, error) {
	return scanTask(s.pool.QueryRow(ctx, "SELECT "+taskCols+" FROM tasks WHERE trigger_id = $1 AND issue_iid = $2", triggerID, iid))
}

func (s *Store) ListTasks(ctx context.Context, ownerID string) ([]cp.Task, error) {
	return s.tasks(ctx, "$1 = '' OR owner_id::text = $1", ownerID)
}

func (s *Store) StartingTasks(ctx context.Context) ([]cp.Task, error) {
	return s.collectTasks(ctx, "SELECT "+taskCols+" FROM tasks WHERE state = 'starting' ORDER BY created_at")
}

func (s *Store) CountNote(ctx context.Context, taskID string, now time.Time, limit int) (counted bool, err error) {
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		// A trava na tarefa põe em fila os comentários simultâneos.
		if err := tx.QueryRow(ctx, "SELECT id FROM tasks WHERE id = $1 FOR UPDATE", taskID).Scan(&taskID); err != nil {
			return mapErr(err)
		}
		if _, err := tx.Exec(ctx, "DELETE FROM task_notes WHERE task_id = $1 AND at <= $2", taskID, now.Add(-time.Hour)); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `INSERT INTO task_notes (task_id, at)
			SELECT $1::text, $2::timestamptz WHERE (SELECT count(*) FROM task_notes WHERE task_id = $1) < $3`, taskID, now, limit)
		if err != nil || tag.RowsAffected() == 0 {
			return err
		}
		counted = true
		_, err = tx.Exec(ctx, "UPDATE tasks SET issue_actions = 0 WHERE id = $1", taskID)
		return err
	})
	return counted && err == nil, err
}

func (s *Store) CountIssueAction(ctx context.Context, taskID string, limit int) (bool, error) {
	var allowed bool
	err := s.pool.QueryRow(ctx, `WITH old AS (SELECT id, issue_actions AS n FROM tasks WHERE id = $1 FOR UPDATE)
		UPDATE tasks SET issue_actions = CASE WHEN old.n < $2 THEN old.n + 1 ELSE old.n END
		FROM old WHERE tasks.id = old.id RETURNING old.n < $2`, taskID, limit).Scan(&allowed)
	return allowed, mapErr(err)
}

func (s *Store) DoneTasks(ctx context.Context) ([]cp.Task, error) {
	return s.collectTasks(ctx, "SELECT "+taskCols+` FROM tasks WHERE state = 'done'
		AND sandbox_id IN (SELECT id FROM sandboxes WHERE state IN ('running', 'suspending', 'suspended')) ORDER BY created_at DESC, id DESC`)
}

func (s *Store) TriggerTasksSince(ctx context.Context, triggerID string, since time.Time) ([]cp.Task, error) {
	return s.tasks(ctx, "trigger_id = $1 AND created_at > $2", triggerID, since)
}

// tasks traz até 200 tarefas, as mais recentes primeiro. where é sempre um texto fixo.
func (s *Store) tasks(ctx context.Context, where string, args ...any) ([]cp.Task, error) {
	return s.collectTasks(ctx, "SELECT "+taskCols+" FROM tasks WHERE "+where+" ORDER BY created_at DESC, id DESC LIMIT 200", args...)
}

func (s *Store) collectTasks(ctx context.Context, sql string, args ...any) ([]cp.Task, error) {
	rows, err := s.pool.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []cp.Task{}
	for rows.Next() {
		t, err := scanTask(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

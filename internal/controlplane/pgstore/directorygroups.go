package pgstore

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	cp "remote-agents/internal/controlplane"
)

// groupGives diz se um grupo recebido por SCIM põe a conta m.user_id no time da ligação l: é o
// grupo que alguém escolheu, com o nome que viu, e a pessoa está nele e pode entrar.
const groupGives = `EXISTS (SELECT 1 FROM directory_groups o JOIN directory_members i ON i.group_id = o.id JOIN directory_users d ON d.id = i.member
	WHERE o.id = l.directory_group AND o.provider = l.provider AND o.name = l.group_name AND d.provider = l.provider
	AND d.account_id = m.user_id AND d.active AND NOT d.conflict AND d.deleted_at IS NULL)`

// groupGaps são as partes de toda conta sobre os grupos do SCIM de $1: extra são os times, e o
// papel de administrador (time vazio), que alguém tem a mais, e missing, os que faltam. $2 é a
// conta; vazio, todas.
const groupGaps = `WITH person AS (
		SELECT id, account_id, active AND NOT conflict AS may FROM directory_users
		WHERE provider = $1 AND deleted_at IS NULL AND account_id IS NOT NULL AND ($2 = '' OR account_id = NULLIF($2, '')::uuid)
	), rules AS (SELECT admin_directory_group AS chiefs, admin_group AS chiefs_name FROM login_groups WHERE provider = $1),
	inside AS (
		SELECT p.account_id, l.team_id, l.role, p.may AND o.name = l.group_name AS gives FROM login_group_links l
		JOIN directory_groups o ON o.id = l.directory_group AND o.provider = l.provider
		JOIN directory_members i ON i.group_id = o.id JOIN person p ON p.id = i.member WHERE l.provider = $1
	), chief AS (
		SELECT p.account_id, p.may AND o.name = r.chiefs_name AS gives FROM rules r
		JOIN directory_groups o ON o.id = r.chiefs AND o.provider = $1
		JOIN directory_members i ON i.group_id = o.id JOIN person p ON p.id = i.member
	), extra AS (
		SELECT m.user_id, m.team_id FROM team_members m JOIN person p ON p.account_id = m.user_id
		WHERE m.from_group = $1 AND NOT m.group_unsure
		AND NOT EXISTS (SELECT 1 FROM inside i WHERE i.account_id = m.user_id AND i.team_id = m.team_id)
		AND NOT EXISTS (SELECT 1 FROM login_group_links l WHERE l.provider = $1 AND l.team_id = m.team_id AND l.directory_group = '')
		UNION ALL
		SELECT u.id, '' FROM users u JOIN person p ON p.account_id = u.id CROSS JOIN rules r
		WHERE r.chiefs <> '' AND u.role = 'admin' AND u.admin_group = $1 AND NOT EXISTS (SELECT 1 FROM chief c WHERE c.account_id = u.id)
	), missing AS (
		SELECT g.account_id AS user_id, g.team_id FROM (
			SELECT account_id, team_id, min(role) AS role FROM inside WHERE gives GROUP BY 1, 2 -- maintainer vem antes de member
		) g LEFT JOIN team_members m ON m.user_id = g.account_id AND m.team_id = g.team_id
		WHERE m.user_id IS NULL OR m.from_group = $1 AND (m.role <> g.role OR m.group_unsure)
		UNION ALL
		SELECT u.id, '' FROM users u JOIN chief c ON c.account_id = u.id WHERE c.gives AND u.role <> 'admin'
	) `

// lockGroups põe em fila as mudanças dos grupos de um provedor. Com shared, só espera por elas:
// quem põe e tira alguém de um time confere os grupos como ficaram.
func lockGroups(ctx context.Context, tx pgx.Tx, provider string, shared bool) error {
	lock := "FOR UPDATE"
	if shared {
		lock = "FOR SHARE"
	}
	_, err := tx.Exec(ctx, "SELECT 1 FROM login_groups WHERE provider = $1 "+lock, provider)
	return err
}

const directoryGroupCols = "id, provider, external_id, name, created_at, updated_at"

func scanDirectoryGroup(row pgx.CollectableRow) (cp.DirectoryGroup, error) {
	var g cp.DirectoryGroup
	err := row.Scan(&g.ID, &g.Provider, &g.ExternalID, &g.Name, &g.CreatedAt, &g.UpdatedAt)
	return g, err
}

func directoryGroup(ctx context.Context, db querier, provider, id string) (cp.DirectoryGroup, error) {
	rows, err := db.Query(ctx, "SELECT "+directoryGroupCols+" FROM directory_groups WHERE provider = $1 AND id = $2", provider, id)
	if err != nil {
		return cp.DirectoryGroup{}, err
	}
	g, err := pgx.CollectOneRow(rows, scanDirectoryGroup)
	if err != nil {
		return g, mapErr(err)
	}
	rows, err = db.Query(ctx, `SELECT member FROM directory_members WHERE group_id = $1 ORDER BY member COLLATE "C"`, id)
	if err != nil {
		return g, err
	}
	g.Members, err = pgx.CollectRows(rows, pgx.RowTo[string])
	return g, err
}

// notedGroups anota que o provedor avisou, fora da transação do grupo: todo login trava a linha.
func (s *Store) notedGroups(ctx context.Context, provider string, at time.Time) error {
	_, err := s.pool.Exec(ctx, "UPDATE directories SET last_change_at = greatest(last_change_at, $2) WHERE provider = $1", provider, at)
	return err
}

// CreateDirectoryGroup guarda um grupo que o provedor mandou.
func (s *Store) CreateDirectoryGroup(ctx context.Context, g cp.DirectoryGroup) (cp.DirectoryGroupChange, error) {
	g.Members, g.UpdatedAt = slices.Compact(slices.Sorted(slices.Values(g.Members))), g.CreatedAt
	err := s.inTx(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "INSERT INTO login_groups (provider) VALUES ($1) ON CONFLICT DO NOTHING", g.Provider); err != nil {
			return err
		}
		if err := lockGroups(ctx, tx, g.Provider, false); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "INSERT INTO directory_groups ("+directoryGroupCols+") VALUES ($1, $2, $3, $4, $5, $5)",
			g.ID, g.Provider, g.ExternalID, g.Name, g.CreatedAt); err != nil {
			return mapErr(err)
		}
		_, err := tx.Exec(ctx, "INSERT INTO directory_members (group_id, member) SELECT $1, unnest($2::text[])", g.ID, g.Members)
		return err
	})
	if err != nil {
		return cp.DirectoryGroupChange{}, err
	}
	return cp.DirectoryGroupChange{Group: g, Added: len(g.Members)}, s.notedGroups(ctx, g.Provider, g.CreatedAt)
}

// ChangeDirectoryGroup muda ou apaga um grupo, se não tira gente demais dos times.
func (s *Store) ChangeDirectoryGroup(ctx context.Context, provider, id string, at time.Time, change func(*cp.DirectoryGroup) error) (out cp.DirectoryGroupChange, err error) {
	err = s.inTx(ctx, func(tx pgx.Tx) error {
		if err := lockGroups(ctx, tx, provider, false); err != nil {
			return err
		}
		before, err := directoryGroup(ctx, tx, provider, id)
		if err != nil {
			return err
		}
		out = cp.DirectoryGroupChange{Before: before, Group: before}
		now := &out.Group
		if now.Members = slices.Clone(before.Members); change == nil {
			now.Members = nil
		} else if err := change(now); err != nil {
			return err
		}
		now.Members = slices.Compact(slices.Sorted(slices.Values(now.Members)))
		added, removed := cp.Missing(now.Members, before.Members), cp.Missing(before.Members, now.Members)
		out.Added, out.Removed = len(added), len(removed)
		if _, err := tx.Exec(ctx, "DELETE FROM directory_members WHERE group_id = $1 AND member = ANY($2)", id, removed); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "INSERT INTO directory_members (group_id, member) SELECT $1, unnest($2::text[])", id, added); err != nil {
			return err
		}
		if change == nil {
			_, err = tx.Exec(ctx, "DELETE FROM directory_groups WHERE id = $1", id)
		} else {
			now.UpdatedAt = at
			_, err = tx.Exec(ctx, "UPDATE directory_groups SET external_id = $2, name = $3, updated_at = $4 WHERE id = $1", id, now.ExternalID, now.Name, at)
		}
		if err != nil {
			return mapErr(err)
		}
		out.Leaving, err = s.brakeLeaves(ctx, tx, provider, id, removed, at)
		return err
	})
	if err != nil {
		return cp.DirectoryGroupChange{}, err
	}
	return out, s.notedGroups(ctx, provider, at)
}

// brakeLeaves conta quem perde um time, ou o papel de administrador, por sair do grupo, e
// recusa se é gente demais para uma hora.
func (s *Store) brakeLeaves(ctx context.Context, tx pgx.Tx, provider, groupID string, removed []string, at time.Time) (int, error) {
	if len(removed) == 0 {
		return 0, nil
	}
	rules, err := s.loginGroups(ctx, tx, provider)
	if err != nil || !rules.ActiveSCIM() {
		return 0, err
	}
	rows, err := tx.Query(ctx, groupGaps+`SELECT DISTINCT d.id FROM extra e JOIN directory_users d ON d.account_id = e.user_id AND d.provider = $1 AND d.deleted_at IS NULL
		WHERE d.id = ANY($4) AND (e.team_id IN (SELECT team_id FROM login_group_links WHERE provider = $1 AND directory_group = $3)
			OR e.team_id = '' AND $3 = (SELECT chiefs FROM rules))`, provider, "", groupID, removed)
	if err != nil {
		return 0, err
	}
	leaving, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil || len(leaving) == 0 {
		return 0, err
	}
	d, err := s.directory(ctx, tx, provider, "")
	if err != nil {
		return 0, err
	}
	var recent int
	if err := tx.QueryRow(ctx, "SELECT count(*) FROM directory_users WHERE provider = $1 AND left_at > $2 AND id <> ALL($3)",
		provider, at.Add(-cp.BrakeWindow), leaving).Scan(&recent); err != nil {
		return 0, err
	}
	if err := d.CheckLeaves(recent, len(leaving)); err != nil {
		return 0, err
	}
	_, err = tx.Exec(ctx, "UPDATE directory_users SET left_at = $2 WHERE id = ANY($1)", leaving, at)
	return len(leaving), err
}

// FindDirectoryGroups traz os grupos de um provedor.
func (s *Store) FindDirectoryGroups(ctx context.Context, provider string, q cp.DirectoryQuery) ([]cp.DirectoryGroup, int, error) {
	if q.Field == cp.DirectoryByID && q.Limit > 0 {
		g, err := directoryGroup(ctx, s.pool, provider, q.Value)
		if errors.Is(err, cp.ErrNotFound) {
			return []cp.DirectoryGroup{}, 0, nil
		}
		return []cp.DirectoryGroup{g}, 1, err
	}
	where := "provider = $1 AND " + map[cp.DirectoryField]string{
		"":                       "$2 = $2",
		cp.DirectoryByID:         "id = $2",
		cp.DirectoryByName:       "lower(name) = lower($2)",
		cp.DirectoryByExternalID: "external_id = $2",
	}[q.Field]
	var total int
	if err := s.pool.QueryRow(ctx, "SELECT count(*) FROM directory_groups WHERE "+where, provider, q.Value).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := s.pool.Query(ctx, "SELECT "+directoryGroupCols+" FROM directory_groups WHERE "+where+" ORDER BY created_at, id OFFSET $3 LIMIT $4", provider, q.Value, q.Offset, q.Limit)
	if err != nil {
		return nil, 0, err
	}
	list, err := pgx.CollectRows(rows, scanDirectoryGroup)
	return list, total, err
}

// ReceivedGroups traz os grupos por nome, com o que impede cada membro de entrar.
func (s *Store) ReceivedGroups(ctx context.Context, provider string) ([]cp.ReceivedGroup, error) {
	// Cada conta é feita uma vez para todos: são até mil grupos, com milhares de membros.
	// A pessoa é achada só pela chave: pelo provedor também, sem estatísticas o banco as varre todas
	// para cada membro.
	rows, err := s.pool.Query(ctx, `WITH state AS (
			SELECT i.group_id, i.member, CASE
				WHEN d.id IS NULL OR d.provider <> $1 OR d.deleted_at IS NOT NULL THEN 'unknown' WHEN d.conflict THEN 'conflict' WHEN NOT d.active THEN 'off' WHEN d.account_id IS NULL THEN 'waiting' ELSE '' END AS state
			FROM directory_groups o JOIN directory_members i ON i.group_id = o.id
			LEFT JOIN directory_users d ON d.id = i.member WHERE o.provider = $1
		), counts AS (
			SELECT group_id, sum(n)::int AS members, jsonb_object_agg(state, n) FILTER (WHERE state <> '') AS pending
			FROM (SELECT group_id, state, count(*) AS n FROM state GROUP BY 1, 2) x GROUP BY 1
		), first AS (
			SELECT * FROM (SELECT *, row_number() OVER (PARTITION BY group_id ORDER BY array_position(ARRAY['unknown', 'conflict', 'off', 'waiting'], state), member COLLATE "C") AS place
				FROM state WHERE state <> '') x WHERE place <= $2
		), issues AS (
			SELECT f.group_id, jsonb_agg(jsonb_build_object('state', f.state, 'profile', coalesce(d.data, '{}'), 'userName', coalesce(d.user_name, f.member)) ORDER BY f.place) AS list
			FROM first f LEFT JOIN directory_users d ON d.id = f.member AND f.state <> 'unknown' GROUP BY 1
		)
		SELECT o.id, o.name, coalesce(c.members, 0), coalesce(c.pending, '{}'), coalesce(i.list, '[]')
		FROM directory_groups o LEFT JOIN counts c ON c.group_id = o.id LEFT JOIN issues i ON i.group_id = o.id
		WHERE o.provider = $1 ORDER BY lower(o.name), o.id`, provider, cp.MaxMemberIssues)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (cp.ReceivedGroup, error) {
		g := cp.ReceivedGroup{Issues: []cp.MemberIssue{}}
		var issues []struct {
			State    cp.MemberState
			Profile  cp.DirectoryProfile
			UserName string
		}
		err := row.Scan(&g.ID, &g.Name, &g.Members, &g.Pending, &issues)
		for _, i := range issues {
			g.Issues = append(g.Issues, cp.MemberIssue{State: i.State, Name: cp.DirectoryUser{Profile: i.Profile, UserName: i.UserName}.Name()})
		}
		return g, err
	})
}

// GroupStanding diz o que os grupos recebidos dão a uma conta.
func (s *Store) GroupStanding(ctx context.Context, provider, accountID string) (cp.GroupStanding, error) {
	rules, err := s.LoginGroups(ctx, provider)
	if err != nil || !rules.ActiveSCIM() {
		return cp.GroupStanding{}, err
	}
	rows, err := s.pool.Query(ctx, "SELECT "+directoryUserCols+" FROM directory_users WHERE provider = $1 AND account_id = $2::uuid AND deleted_at IS NULL", provider, accountID)
	if err != nil {
		return cp.GroupStanding{}, err
	}
	u, err := pgx.CollectOneRow(rows, scanDirectoryUser)
	if errors.Is(err, pgx.ErrNoRows) {
		return cp.GroupStanding{}, nil
	}
	if err != nil {
		return cp.GroupStanding{}, err
	}
	rows, err = s.pool.Query(ctx, "SELECT "+directoryGroupCols+" FROM directory_groups WHERE provider = $1 AND id IN (SELECT group_id FROM directory_members WHERE member = $2)", provider, u.ID)
	if err != nil {
		return cp.GroupStanding{}, err
	}
	in, err := pgx.CollectRows(rows, scanDirectoryGroup)
	if err != nil {
		return cp.GroupStanding{}, err
	}
	out := rules.Standing(u, in)
	rows, err = s.pool.Query(ctx, "SELECT team_id FROM team_members WHERE user_id = $1::uuid AND from_group = $2 AND group_unsure ORDER BY team_id", accountID, provider)
	if err != nil {
		return cp.GroupStanding{}, err
	}
	out.Unsure, err = pgx.CollectRows(rows, pgx.RowTo[string])
	return out, err
}

// GroupGaps são as contas que não estão como os grupos recebidos dizem.
func (s *Store) GroupGaps(ctx context.Context, provider, accountID string, limit int) ([]string, error) {
	rules, err := s.LoginGroups(ctx, provider)
	if err != nil || !rules.ActiveSCIM() {
		return nil, err
	}
	rows, err := s.pool.Query(ctx, groupGaps+`SELECT user_id::text FROM (SELECT user_id, 0 AS place FROM extra UNION ALL SELECT user_id, 1 FROM missing) x
		GROUP BY user_id ORDER BY min(place), user_id LIMIT $3`, provider, accountID, limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// SetGroupAdmin dá ou tira o papel de administrador, se o grupo ainda o diz.
func (s *Store) SetGroupAdmin(ctx context.Context, accountID, provider string, admin bool) error {
	return s.inTx(ctx, func(tx pgx.Tx) error {
		if err := lockGroups(ctx, tx, provider, true); err != nil {
			return err
		}
		rules, err := s.loginGroups(ctx, tx, provider)
		if err != nil {
			return err
		}
		if !rules.ActiveSCIM() {
			return cp.ErrNotFound
		}
		admins, err := lockAdmins(ctx, tx)
		if err != nil {
			return err
		}
		from, change := "missing", "role = 'admin', admin_group = $1, external_role = true"
		if !admin {
			from, change = "extra", "role = 'dev', admin_group = '', external_role = false"
		}
		var says bool
		if err := tx.QueryRow(ctx, groupGaps+"SELECT EXISTS (SELECT 1 FROM "+from+" WHERE team_id = '')", provider, accountID).Scan(&says); err != nil {
			return err
		}
		if !says {
			return cp.ErrNotFound
		}
		if !admin && slices.Equal(admins, []string{accountID}) {
			return cp.ErrLastAdmin
		}
		_, err = tx.Exec(ctx, "UPDATE users SET "+change+" WHERE id = $2::uuid AND $1 <> ''", provider, accountID)
		return err
	})
}

// reviewDirectory separa, no banco, as pessoas que pedem atenção: um provedor manda milhares.
// Por conta de quem foi desligada só se procura pelo e-mail, que não prova de quem ela é.
const reviewDirectory = `WITH person AS (
		SELECT id, account_id, data, user_name, active, conflict, restored, created_at, coalesce(nullif(data->>'email', ''), user_name) AS email
		FROM directory_users WHERE provider = $1 AND deleted_at IS NULL
	), own AS (SELECT * FROM users WHERE CASE $1 WHEN '` + cp.SSOProvider + `' THEN NOT starts_with(subject, '` + cp.LocalPrefix + `')
			AND NOT (starts_with(subject, '` + cp.LoginProviderPrefix + `') AND strpos(subject, '|') > 0) ELSE starts_with(subject, $1 || '|') END
	), lost AS (SELECT id, lower(email) AS email FROM person WHERE account_id IS NULL AND NOT active AND NOT restored
		UNION SELECT id, lower(user_name) FROM person WHERE account_id IS NULL AND NOT active AND NOT restored
	), alike AS (SELECT DISTINCT ON (l.id) l.id, u.id AS account_id FROM lost l JOIN own u ON lower(u.email) = l.email AND u.email <> '' AND NOT u.disabled
		ORDER BY l.id, lower(u.name), u.id
	), found AS (
		SELECT CASE WHEN p.account_id IS NULL AND NOT p.active AND NOT p.restored THEN 'lost' WHEN p.conflict THEN 'conflict'
				WHEN p.restored THEN 'restored' WHEN p.account_id IS NULL THEN 'waiting' END AS problem,
			p.data, p.user_name, p.email, coalesce(p.account_id, a.account_id) AS account_id, p.created_at, p.id
		FROM person p LEFT JOIN alike a ON a.id = p.id
		UNION ALL
		SELECT 'unmanaged', '{}', name, email, id, created_at, id::text FROM own u WHERE NOT disabled AND $3
			AND NOT EXISTS (SELECT 1 FROM person p WHERE p.account_id = u.id)
		UNION ALL
		SELECT 'other_account', '{}', o.name, o.email, o.id, o.created_at, o.id::text FROM own u JOIN users o ON lower(o.email) = lower(u.email) AND o.id <> u.id AND NOT o.disabled
			WHERE u.blocked_by_provider AND u.email <> ''
	), placed AS (SELECT *, count(*) OVER w AS n, row_number() OVER (w ORDER BY problem = 'lost' AND account_id IS NULL, created_at, id) AS place
		FROM found WHERE problem IS NOT NULL WINDOW w AS (PARTITION BY problem))
	SELECT problem, n, data, user_name, email, coalesce(account_id::text, '') FROM placed WHERE place <= $2 ORDER BY problem, place`

// ReviewDirectory conta as pessoas de um provedor e traz as que pedem atenção.
func (s *Store) ReviewDirectory(ctx context.Context, provider string, limit int) (cp.DirectoryReview, error) {
	v := cp.DirectoryReview{Attention: []cp.DirectoryAttention{}, Pending: map[cp.DirectoryProblem]int{}}
	var enabled bool
	if err := s.pool.QueryRow(ctx, `SELECT count(*), count(*) FILTER (WHERE NOT active AND NOT restored), EXISTS (SELECT 1 FROM directories WHERE provider = $1 AND enabled)
		FROM directory_users WHERE provider = $1 AND deleted_at IS NULL`, provider).Scan(&v.Total, &v.Off, &enabled); err != nil {
		return v, err
	}
	rows, err := s.pool.Query(ctx, reviewDirectory, provider, limit, enabled)
	if err != nil {
		return v, err
	}
	var (
		a cp.DirectoryAttention
		u cp.DirectoryUser
		n int
	)
	_, err = pgx.ForEachRow(rows, []any{&a.Problem, &n, &u.Profile, &u.UserName, &a.Email, &a.UserID}, func() error {
		a.Name, v.Pending[a.Problem] = u.Name(), n
		v.Attention = append(v.Attention, a)
		u.Profile = cp.DirectoryProfile{}
		return nil
	})
	return v, err
}

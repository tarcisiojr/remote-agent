package pgstore

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	cp "remote-agents/internal/controlplane"
)

// ChatChannels traz os serviços configurados, por nome.
func (s *Store) ChatChannels(ctx context.Context) ([]cp.ChatChannel, error) {
	rows, err := s.pool.Query(ctx, "SELECT service, enabled, account, name, updated_at, received_at, sent_at, failed_at, failure FROM chat_channels ORDER BY service")
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (cp.ChatChannel, error) {
		var c cp.ChatChannel
		err := row.Scan(&c.Service, &c.Enabled, &c.Account, &c.Name, &c.UpdatedAt, &c.ReceivedAt, &c.SentAt, &c.FailedAt, &c.Failure)
		return c, err
	})
}

// PutChatChannel grava a configuração do canal.
func (s *Store) PutChatChannel(ctx context.Context, c cp.ChatChannel) error {
	return s.inTx(ctx, func(tx pgx.Tx) error {
		for _, table := range []string{"chat_links", "chat_codes"} {
			if _, err := tx.Exec(ctx, "DELETE FROM "+table+" WHERE service = $1 AND EXISTS (SELECT 1 FROM chat_channels WHERE service = $1 AND account <> $2)", c.Service, c.Account); err != nil {
				return err
			}
		}
		_, err := tx.Exec(ctx, `INSERT INTO chat_channels (service, enabled, account, name, updated_at) VALUES ($1, $2, $3, $4, $5)
			ON CONFLICT (service) DO UPDATE SET enabled = $2, account = $3, name = $4, updated_at = $5`, c.Service, c.Enabled, c.Account, c.Name, c.UpdatedAt)
		return err
	})
}

// DeleteChatChannel apaga o canal, com as contas ligadas a ele.
func (s *Store) DeleteChatChannel(ctx context.Context, service string) error {
	return s.changeOne(ctx, "DELETE FROM chat_channels WHERE service = $1", service)
}

// NoteChatChannel guarda como vai o canal.
func (s *Store) NoteChatChannel(ctx context.Context, service string, received, sent bool, failure string, at time.Time) error {
	_, err := s.pool.Exec(ctx, `UPDATE chat_channels SET received_at = CASE WHEN $2 THEN $5 ELSE received_at END, sent_at = CASE WHEN $3 THEN $5 ELSE sent_at END,
		failed_at = CASE WHEN $4 <> '' THEN $5 ELSE failed_at END, failure = CASE WHEN $4 <> '' THEN $4 ELSE failure END WHERE service = $1`,
		service, received, sent, failure, at)
	return err
}

// PutChatCode troca o código da pessoa no serviço.
func (s *Store) PutChatCode(ctx context.Context, userID, service, hash string, expires time.Time) error {
	return s.inTx(ctx, func(tx pgx.Tx) error {
		// A trava na pessoa, como em CreateAPIToken: um código pedido enquanto a senha é
		// redefinida não sobra depois dela.
		var closed bool
		if err := tx.QueryRow(ctx, "SELECT disabled OR must_change_password FROM users WHERE id::text = $1 FOR UPDATE", userID).Scan(&closed); err != nil {
			return mapErr(err)
		}
		if closed {
			return cp.ErrForbidden
		}
		_, err := tx.Exec(ctx, `INSERT INTO chat_codes (user_id, service, hash, expires_at) VALUES ($1, $2, $3, $4)
			ON CONFLICT (user_id, service) DO UPDATE SET hash = $3, expires_at = $4`, userID, service, hash, expires)
		return parentGone(err)
	})
}

// parentGone traduz a falta do que a linha referencia: apagaram o canal, a conta ou a sandbox.
func parentGone(err error) error {
	if pgErr, ok := errors.AsType[*pgconn.PgError](err); ok && pgErr.SQLState() == "23503" {
		return cp.ErrNotFound
	}
	return mapErr(err)
}

// TakeChatCode gasta o código e liga a conta a quem o gerou.
func (s *Store) TakeChatCode(ctx context.Context, hash string, l cp.ChatLink) (cp.ChatLink, error) {
	taken := false
	err := s.inTx(ctx, func(tx pgx.Tx) error {
		var expires time.Time
		err := tx.QueryRow(ctx, "DELETE FROM chat_codes WHERE hash = $1 AND service = $2 RETURNING user_id::text, expires_at", hash, l.Service).Scan(&l.UserID, &expires)
		if err != nil {
			return mapErr(err)
		}
		if !expires.After(l.CreatedAt) {
			return cp.ErrNotFound
		}
		var owner string
		err = tx.QueryRow(ctx, "SELECT user_id::text FROM chat_links WHERE service = $1 AND account = $2 FOR UPDATE", l.Service, l.Account).Scan(&owner)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if taken = err == nil && owner != l.UserID; taken {
			return nil // o código fica gasto
		}
		// Quem liga a mesma conta de novo só troca a conversa: os fios dela ficam.
		if _, err := tx.Exec(ctx, "DELETE FROM chat_links WHERE user_id = $1 AND service = $2 AND account <> $3", l.UserID, l.Service, l.Account); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `INSERT INTO chat_links (user_id, service, account, name, channel, created_at) VALUES ($1, $2, $3, $4, $5, $6)
			ON CONFLICT (user_id, service) DO UPDATE SET name = $4, channel = $5`, l.UserID, l.Service, l.Account, l.Name, l.Channel, l.CreatedAt)
		return mapErr(err)
	})
	if err == nil && taken {
		err = cp.ErrChatTaken
	}
	return l, err
}

const chatLinkCols = "SELECT user_id::text, service, account, name, channel, created_at FROM chat_links "

func scanChatLink(row pgx.CollectableRow) (cp.ChatLink, error) {
	var l cp.ChatLink
	err := row.Scan(&l.UserID, &l.Service, &l.Account, &l.Name, &l.Channel, &l.CreatedAt)
	return l, err
}

// ChatLinks traz as contas da pessoa; vazio, as de todos.
func (s *Store) ChatLinks(ctx context.Context, userID string) ([]cp.ChatLink, error) {
	rows, err := s.pool.Query(ctx, chatLinkCols+"WHERE $1 = '' OR user_id::text = $1 ORDER BY user_id, service", userID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, scanChatLink)
}

// ChatAccount acha a conta pelo que o serviço diz dela.
func (s *Store) ChatAccount(ctx context.Context, service, account string) (cp.ChatLink, error) {
	rows, err := s.pool.Query(ctx, chatLinkCols+"WHERE service = $1 AND account = $2", service, account)
	if err != nil {
		return cp.ChatLink{}, err
	}
	l, err := pgx.CollectExactlyOneRow(rows, scanChatLink)
	return l, mapErr(err)
}

// DeleteChatLink desfaz a ligação, com os fios dela.
func (s *Store) DeleteChatLink(ctx context.Context, userID, service string) error {
	return s.changeOne(ctx, "DELETE FROM chat_links WHERE user_id = $1 AND service = $2", userID, service)
}

// ChatThreads traz os fios.
func (s *Store) ChatThreads(ctx context.Context, f cp.ChatThreadFilter) ([]cp.ChatThread, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, user_id::text, service, sandbox_id, session, session_created_at, channel, thread, told_at, awaiting, muted FROM chat_threads
		WHERE ($1 = '' OR user_id::text = $1) AND ($2 = '' OR service = $2) AND ($3 = '' OR sandbox_id = $3) AND ($4 = '' OR session = $4)
		AND ($5 = '' OR channel = $5) AND ($6 = '' OR thread = $6) AND (NOT $7 OR awaiting) ORDER BY id`,
		f.UserID, f.Service, f.SandboxID, f.Session, f.Channel, f.Thread, f.Awaiting)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (cp.ChatThread, error) {
		var t cp.ChatThread
		err := row.Scan(&t.ID, &t.UserID, &t.Service, &t.SandboxID, &t.Session, &t.SessionCreatedAt, &t.Channel, &t.Thread, &t.ToldAt, &t.Awaiting, &t.Muted)
		return t, err
	})
}

// PutChatThread cria o fio da sessão ou troca o que muda nele.
func (s *Store) PutChatThread(ctx context.Context, t cp.ChatThread) error {
	_, err := s.pool.Exec(ctx, `INSERT INTO chat_threads (id, user_id, service, sandbox_id, session, session_created_at, channel, thread, told_at, awaiting, muted)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
		ON CONFLICT (user_id, service, sandbox_id, session, session_created_at) DO UPDATE SET channel = $7, thread = $8, told_at = $9, awaiting = $10, muted = $11`,
		t.ID, t.UserID, t.Service, t.SandboxID, t.Session, t.SessionCreatedAt, t.Channel, t.Thread, t.ToldAt, t.Awaiting, t.Muted)
	return parentGone(err)
}

// TakeChatMessage reserva a mensagem e conta as da mesma conta desde since.
func (s *Store) TakeChatMessage(ctx context.Context, m cp.ChatMessage, since time.Time) (int, error) {
	tag, err := s.pool.Exec(ctx, "INSERT INTO chat_messages (service, id, account, channel, thread, received_at) VALUES ($1, $2, $3, $4, $5, $6) ON CONFLICT DO NOTHING",
		m.Service, m.ID, m.Account, m.Channel, m.Thread, m.ReceivedAt)
	if err != nil {
		return 0, err
	}
	if tag.RowsAffected() == 0 {
		return 0, cp.ErrConflict
	}
	n := 0
	err = s.pool.QueryRow(ctx, "SELECT count(*) FROM chat_messages WHERE service = $1 AND account = $2 AND received_at > $3", m.Service, m.Account, since).Scan(&n)
	return n, err
}

// EndChatMessage diz que a mensagem teve resposta.
func (s *Store) EndChatMessage(ctx context.Context, service, id string) error {
	return s.changeOne(ctx, "UPDATE chat_messages SET done = true WHERE service = $1 AND id = $2", service, id)
}

// LostChatMessages traz as que ficaram sem resposta, das mais antigas.
func (s *Store) LostChatMessages(ctx context.Context, service string, stuck time.Time, except []string, limit int) ([]cp.ChatMessage, error) {
	rows, err := s.pool.Query(ctx, `SELECT service, id, account, channel, thread, received_at FROM chat_messages
		WHERE NOT done AND service = $1 AND received_at <= $2 AND channel <> ALL(coalesce($3::text[], '{}')) ORDER BY received_at, id LIMIT $4`, service, stuck, except, limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (cp.ChatMessage, error) {
		var m cp.ChatMessage
		err := row.Scan(&m.Service, &m.ID, &m.Account, &m.Channel, &m.Thread, &m.ReceivedAt)
		return m, err
	})
}

// ForgetChatMessages apaga as recebidas antes de old.
func (s *Store) ForgetChatMessages(ctx context.Context, old time.Time) (int, error) {
	n := 0
	err := s.pool.QueryRow(ctx, "WITH gone AS (DELETE FROM chat_messages WHERE received_at < $1 RETURNING done) SELECT count(*) FROM gone WHERE NOT done", old).Scan(&n)
	return n, err
}

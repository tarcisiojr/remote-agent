package pgstore

import (
	"context"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	cp "remote-agents/internal/controlplane"
)

const factorCols = `id, user_id::text, kind, created_at, replaces, confirmed_at, (SELECT count(*) FROM recovery_codes r WHERE r.user_id = second_factors.user_id)`

func (s *Store) factor(ctx context.Context, where, userID string) (cp.SecondFactor, error) {
	var f cp.SecondFactor
	err := s.pool.QueryRow(ctx, "SELECT "+factorCols+" FROM second_factors WHERE user_id::text = $1 AND "+where, userID).
		Scan(&f.ID, &f.UserID, &f.Kind, &f.CreatedAt, &f.Replaces, &f.ConfirmedAt, &f.RecoveryLeft)
	return f, mapErr(err)
}

// SecondFactor devolve o fator que vale.
func (s *Store) SecondFactor(ctx context.Context, userID string) (cp.SecondFactor, error) {
	return s.factor(ctx, "confirmed_at IS NOT NULL", userID)
}

// PendingFactor devolve o que falta confirmar.
func (s *Store) PendingFactor(ctx context.Context, userID string) (cp.SecondFactor, error) {
	return s.factor(ctx, "confirmed_at IS NULL", userID)
}

// lockUser põe em fila as mudanças no fator de uma pessoa.
func lockUser(ctx context.Context, tx pgx.Tx, userID string) error {
	var id string
	return mapErr(tx.QueryRow(ctx, "SELECT id::text FROM users WHERE id::text = $1 FOR UPDATE", userID).Scan(&id))
}

func deleteFactors(ctx context.Context, tx pgx.Tx, where string, args ...any) ([]string, error) {
	rows, err := tx.Query(ctx, "DELETE FROM second_factors WHERE "+where+" RETURNING id", args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// PutPendingFactor guarda um por confirmar, no lugar do anterior.
func (s *Store) PutPendingFactor(ctx context.Context, f cp.SecondFactor) (replaced string, err error) {
	err = s.inTx(ctx, func(tx pgx.Tx) error {
		replaced = ""
		if err := lockUser(ctx, tx, f.UserID); err != nil {
			return err
		}
		old, err := deleteFactors(ctx, tx, "user_id::text = $1 AND kind = $2 AND confirmed_at IS NULL", f.UserID, f.Kind)
		if err != nil {
			return err
		}
		if len(old) > 0 {
			replaced = old[0]
		}
		_, err = tx.Exec(ctx, "INSERT INTO second_factors (id, user_id, kind, created_at, replaces) VALUES ($1, $2, $3, $4, $5)", f.ID, f.UserID, f.Kind, f.CreatedAt, f.Replaces)
		return err
	})
	return replaced, mapErr(err)
}

// TryFactor conta uma tentativa, com o fator travado enquanto a conta é feita.
func (s *Store) TryFactor(ctx context.Context, id string, now time.Time) (tries cp.FactorTries, err error) {
	err = s.inTx(ctx, func(tx pgx.Tx) error {
		var hour, day *time.Time
		tries = cp.FactorTries{}
		if err := tx.QueryRow(ctx, "SELECT hour_failures, hour_since, day_failures, day_since FROM second_factors WHERE id = $1 FOR UPDATE", id).
			Scan(&tries.Hour.Count, &hour, &tries.Day.Count, &day); err != nil {
			return err
		}
		if hour != nil && day != nil {
			tries.Hour.Since, tries.Day.Since = *hour, *day
		}
		if tries = tries.Next(now); tries.Refused {
			return nil
		}
		_, err := tx.Exec(ctx, "UPDATE second_factors SET hour_failures = $2, hour_since = $3, day_failures = $4, day_since = $5 WHERE id = $1",
			id, tries.Hour.Count, tries.Hour.Since, tries.Day.Count, tries.Day.Since)
		return err
	})
	return tries, mapErr(err)
}

// noFailures zera as tentativas de um fator.
const noFailures = "hour_failures = 0, hour_since = NULL, day_failures = 0, day_since = NULL"

// UseFactorStep gasta o código de um passo.
func (s *Store) UseFactorStep(ctx context.Context, id string, step int64) error {
	tag, err := s.pool.Exec(ctx, "UPDATE second_factors SET last_step = $2, "+noFailures+" WHERE id = $1 AND last_step < $2", id, step)
	if err == nil && tag.RowsAffected() == 0 {
		return cp.ErrConflict
	}
	return err
}

func putRecoveryCodes(ctx context.Context, tx pgx.Tx, userID string, hashes []string) error {
	if _, err := tx.Exec(ctx, "DELETE FROM recovery_codes WHERE user_id::text = $1", userID); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, "INSERT INTO recovery_codes (user_id, code_hash) SELECT $1::uuid, unnest($2::text[])", userID, hashes)
	return err
}

// ActivateFactor troca o fator da pessoa.
func (s *Store) ActivateFactor(ctx context.Context, a cp.FactorActivation) (dropped int, err error) {
	err = s.inTx(ctx, func(tx pgx.Tx) error {
		dropped = 0
		if err := lockUser(ctx, tx, a.UserID); err != nil {
			return err
		}
		// Quem só provou a senha não troca o fator que outro pedido acabou de ligar.
		old, err := deleteFactors(ctx, tx, "user_id::text = $1 AND confirmed_at IS NOT NULL", a.UserID)
		if err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `UPDATE second_factors SET confirmed_at = $3, last_step = $4, `+noFailures+`
			WHERE id = $1 AND user_id::text = $2 AND confirmed_at IS NULL AND replaces = $5`, a.ID, a.UserID, a.At, a.Step, strings.Join(old, " "))
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return cp.ErrConflict
		}
		if err := putRecoveryCodes(ctx, tx, a.UserID, a.RecoveryHashes); err != nil {
			return err
		}
		if a.PasswordHash != "" {
			if _, err := tx.Exec(ctx, "UPDATE users SET password_hash = $2, must_change_password = false WHERE id::text = $1", a.UserID, a.PasswordHash); err != nil {
				return err
			}
		}
		if err := endLogins(ctx, tx, a.UserID); err != nil || !a.DropTokens {
			return err
		}
		tag, err = tx.Exec(ctx, "DELETE FROM api_tokens WHERE owner_id::text = $1", a.UserID)
		dropped = int(tag.RowsAffected())
		return err
	})
	return dropped, mapErr(err)
}

// endLogins encerra os logins da pessoa, também os que esperavam o segundo fator.
func endLogins(ctx context.Context, tx pgx.Tx, userID string) error {
	_, err := tx.Exec(ctx, `WITH steps AS (DELETE FROM login_steps WHERE user_id::text = $1)
		DELETE FROM web_sessions WHERE user_id::text = $1`, userID)
	return err
}

// SetRecoveryCodes troca os códigos de recuperação.
func (s *Store) SetRecoveryCodes(ctx context.Context, factorID string, hashes []string) error {
	return mapErr(s.inTx(ctx, func(tx pgx.Tx) error {
		var userID string
		// A trava no fator: se ele for desligado ao mesmo tempo, não sobram códigos.
		if err := tx.QueryRow(ctx, "SELECT user_id::text FROM second_factors WHERE id = $1 AND confirmed_at IS NOT NULL FOR UPDATE", factorID).Scan(&userID); err != nil {
			return err
		}
		return putRecoveryCodes(ctx, tx, userID, hashes)
	}))
}

// UseRecoveryCode gasta um código de recuperação.
func (s *Store) UseRecoveryCode(ctx context.Context, userID, hash string) (left int, err error) {
	// O comando ainda vê a linha que apaga.
	err = s.pool.QueryRow(ctx, `WITH used AS (DELETE FROM recovery_codes WHERE user_id::text = $1 AND code_hash = $2 RETURNING 1),
			fresh AS (UPDATE second_factors SET `+noFailures+` WHERE user_id::text = $1 AND confirmed_at IS NOT NULL AND EXISTS (SELECT 1 FROM used))
		SELECT (SELECT count(*) FROM recovery_codes WHERE user_id::text = $1) - 1 FROM used`, userID, hash).Scan(&left)
	return left, mapErr(err)
}

// DeleteFactors apaga os fatores e os códigos da pessoa.
func (s *Store) DeleteFactors(ctx context.Context, userID string, withLogins bool) (gone []string, err error) {
	err = s.inTx(ctx, func(tx pgx.Tx) error {
		if err := lockUser(ctx, tx, userID); err != nil {
			return err
		}
		if gone, err = deleteFactors(ctx, tx, "user_id::text = $1", userID); err != nil {
			return err
		}
		if err := putRecoveryCodes(ctx, tx, userID, nil); err != nil {
			return err
		}
		if withLogins {
			return endLogins(ctx, tx, userID)
		}
		_, err := tx.Exec(ctx, "UPDATE web_sessions SET second_factor = false WHERE user_id::text = $1", userID)
		return err
	})
	return gone, mapErr(err)
}

// CreateLoginStep guarda um login à espera, com o hash do cookie.
func (s *Store) CreateLoginStep(ctx context.Context, token string, l cp.LoginStep) error {
	_, err := s.pool.Exec(ctx, "INSERT INTO login_steps (token_hash, user_id, setup, password_hash, expires_at) VALUES ($1, $2, $3, $4, $5)",
		hashToken(token), l.UserID, l.Setup, l.PasswordHash, l.ExpiresAt)
	return mapErr(err)
}

const loginStepCols = "user_id::text, setup, password_hash, expires_at"

func scanLoginStep(row pgx.Row) (l cp.LoginStep, err error) {
	err = row.Scan(&l.UserID, &l.Setup, &l.PasswordHash, &l.ExpiresAt)
	return l, mapErr(err)
}

// TryLoginStep conta uma tentativa no login à espera.
func (s *Store) TryLoginStep(ctx context.Context, token string, now time.Time, most int) (cp.LoginStep, error) {
	return scanLoginStep(s.pool.QueryRow(ctx, `UPDATE login_steps SET attempts = attempts + 1
		WHERE token_hash = $1 AND expires_at > $2 AND attempts < $3 RETURNING `+loginStepCols, hashToken(token), now, most))
}

// GetLoginStep acha o login à espera.
func (s *Store) GetLoginStep(ctx context.Context, token string, now time.Time) (cp.LoginStep, error) {
	return scanLoginStep(s.pool.QueryRow(ctx, "SELECT "+loginStepCols+" FROM login_steps WHERE token_hash = $1 AND expires_at > $2", hashToken(token), now))
}

// EndLoginStep o gasta.
func (s *Store) EndLoginStep(ctx context.Context, token string) error {
	return s.changeOne(ctx, "DELETE FROM login_steps WHERE token_hash = $1", hashToken(token))
}

// SweepLoginSteps apaga os vencidos.
func (s *Store) SweepLoginSteps(ctx context.Context, now time.Time) error {
	_, err := s.pool.Exec(ctx, "DELETE FROM login_steps WHERE expires_at <= $1", now)
	return err
}

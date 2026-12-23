package pgstore

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"

	cp "remote-agents/internal/controlplane"
)

// CountPlaybookUse soma um uso do playbook.
func (s *Store) CountPlaybookUse(ctx context.Context, id string) error {
	return s.changeOne(ctx, "UPDATE profile_items SET uses = uses + 1 WHERE id = $1 AND kind = 'playbook'", id)
}

// PlaybookTriggers traz os gatilhos e agendamentos que usam o playbook.
func (s *Store) PlaybookTriggers(ctx context.Context, id string) ([]cp.Trigger, error) {
	return s.triggers(ctx, "playbook ->> 'id' = $1", id)
}

// samePlaybook compara o playbook gravado com o lido antes; os argumentos são de pinOf.
const samePlaybook = "(playbook ->> 'id' IS NOT DISTINCT FROM $%d AND (playbook ->> 'version')::int IS NOT DISTINCT FROM $%d)"

// pinOf é o playbook e a versão que o gatilho segue; nulos, se nenhum.
func pinOf(t cp.Trigger) (id *string, version *int) {
	if t.Playbook == nil {
		return nil, nil
	}
	return &t.Playbook.ID, &t.Playbook.Version
}

// SetTriggerInstructions troca, juntos, as instruções e o playbook de onde saíram.
func (s *Store) SetTriggerInstructions(ctx context.Context, old cp.Trigger, text string, p *cp.TriggerPlaybook) error {
	return s.inTx(ctx, func(tx pgx.Tx) error {
		id, version := pinOf(old)
		tag, err := tx.Exec(ctx, "UPDATE triggers SET instructions = $2, playbook = $3 WHERE id = $1 AND "+fmt.Sprintf(samePlaybook, 4, 5), old.ID, text, p, id, version)
		if err != nil {
			return mapErr(err)
		}
		return s.changedFrom(ctx, tx, tag.RowsAffected(), "triggers", old.ID)
	})
}

// FirstPrompt é o pedido que a sandbox ainda não recebeu.
func (s *Store) FirstPrompt(ctx context.Context, sandboxID string) (cp.FirstPrompt, error) {
	return scanPrompt(s.pool.QueryRow(ctx, "SELECT text, agent FROM sandbox_prompts WHERE sandbox_id = $1", sandboxID))
}

// SetFirstPrompt guarda o pedido no lugar do que houver.
func (s *Store) SetFirstPrompt(ctx context.Context, sandboxID string, p cp.FirstPrompt) error {
	return s.changeOne(ctx, `INSERT INTO sandbox_prompts (sandbox_id, text, agent) SELECT id, $2, $3 FROM sandboxes WHERE id = $1
		ON CONFLICT (sandbox_id) DO UPDATE SET text = $2, agent = $3`, sandboxID, p.Text, p.Agent)
}

// TakeFirstPrompt lê e apaga num comando só: de duas sessões juntas, uma o leva.
func (s *Store) TakeFirstPrompt(ctx context.Context, sandboxID string) (cp.FirstPrompt, error) {
	return scanPrompt(s.pool.QueryRow(ctx, "DELETE FROM sandbox_prompts WHERE sandbox_id = $1 RETURNING text, agent", sandboxID))
}

func scanPrompt(row pgx.Row) (p cp.FirstPrompt, err error) {
	err = row.Scan(&p.Text, &p.Agent)
	return p, mapErr(err)
}

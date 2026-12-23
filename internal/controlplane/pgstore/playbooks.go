package pgstore

import (
	"context"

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

// FirstPrompt é o pedido que a sandbox ainda não recebeu.
func (s *Store) FirstPrompt(ctx context.Context, sandboxID string) (string, error) {
	var text string
	err := s.pool.QueryRow(ctx, "SELECT text FROM sandbox_prompts WHERE sandbox_id = $1", sandboxID).Scan(&text)
	return text, mapErr(err)
}

// SetFirstPrompt troca o pedido; vazio o apaga.
func (s *Store) SetFirstPrompt(ctx context.Context, sandboxID, text string) error {
	if text == "" {
		return s.changeOne(ctx, "DELETE FROM sandbox_prompts WHERE sandbox_id = $1", sandboxID)
	}
	return s.changeOne(ctx, `INSERT INTO sandbox_prompts (sandbox_id, text) SELECT id, $2 FROM sandboxes WHERE id = $1
		ON CONFLICT (sandbox_id) DO UPDATE SET text = $2`, sandboxID, text)
}

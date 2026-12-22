package pgstore

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	cp "remote-agents/internal/controlplane"
)

// AgentSettings devolve nil quando o administrador não mudou nada.
func (s *Store) AgentSettings(ctx context.Context) (*cp.AgentSettings, error) {
	var a cp.AgentSettings
	err := s.pool.QueryRow(ctx, "SELECT settings FROM platform_agents").Scan(&a)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return &a, err
}

// SetAgentSettings guarda os agentes homologados; nil volta aos da instalação.
func (s *Store) SetAgentSettings(ctx context.Context, a *cp.AgentSettings) error {
	if a == nil {
		_, err := s.pool.Exec(ctx, "DELETE FROM platform_agents")
		return err
	}
	_, err := s.pool.Exec(ctx, `INSERT INTO platform_agents (settings) VALUES ($1)
		ON CONFLICT (id) DO UPDATE SET settings = $1, updated_at = now()`, a)
	return err
}

// CustomAgents devolve os agentes cadastrados.
func (s *Store) CustomAgents(ctx context.Context) ([]cp.Agent, error) {
	rows, err := s.pool.Query(ctx, "SELECT agent, digest, signature, adoptable FROM custom_agents ORDER BY id")
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (cp.Agent, error) {
		var a cp.Agent
		err := row.Scan(&a, &a.Proof.Digest, &a.Proof.Signature, &a.Proof.Adoptable)
		a.Enabled, a.Default = false, false
		return a, err
	})
}

// SaveCustomAgent cria ou substitui o agente com o mesmo id.
func (s *Store) SaveCustomAgent(ctx context.Context, a cp.Agent) error {
	a.Enabled, a.Default = false, false
	_, err := s.pool.Exec(ctx, `INSERT INTO custom_agents (id, agent, digest, signature, adoptable) VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (id) DO UPDATE SET agent = $2, digest = $3, signature = $4, adoptable = $5, updated_at = now()`, a.ID, a, a.Proof.Digest, a.Proof.Signature, a.Proof.Adoptable)
	return err
}

// SetAgentProof troca a prova da imagem do agente, se ela ainda é a mesma. Só ela: o
// administrador pode estar mudando o resto.
func (s *Store) SetAgentProof(ctx context.Context, id, image string, p cp.ImageProof) error {
	tag, err := s.pool.Exec(ctx, `UPDATE custom_agents SET digest = $3, signature = $4, adoptable = $5
		WHERE id = $1 AND agent->>'image' = $2`, id, image, p.Digest, p.Signature, p.Adoptable)
	if err == nil && tag.RowsAffected() == 0 {
		return cp.ErrNotFound
	}
	return err
}

// DeleteCustomAgent apaga o agente cadastrado.
func (s *Store) DeleteCustomAgent(ctx context.Context, id string) error {
	tag, err := s.pool.Exec(ctx, "DELETE FROM custom_agents WHERE id = $1", id)
	if err == nil && tag.RowsAffected() == 0 {
		return cp.ErrNotFound
	}
	return err
}

// AgentLeftovers devolve as imagens de agentes à espera de remoção.
func (s *Store) AgentLeftovers(ctx context.Context) ([]string, error) {
	rows, err := s.pool.Query(ctx, "SELECT image FROM agent_leftovers ORDER BY image")
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// AddAgentLeftover guarda a imagem para remover depois; repetir não muda nada.
func (s *Store) AddAgentLeftover(ctx context.Context, image string) error {
	_, err := s.pool.Exec(ctx, "INSERT INTO agent_leftovers (image) VALUES ($1) ON CONFLICT DO NOTHING", image)
	return err
}

// DeleteAgentLeftover tira a imagem da lista; ausente, não faz nada.
func (s *Store) DeleteAgentLeftover(ctx context.Context, image string) error {
	_, err := s.pool.Exec(ctx, "DELETE FROM agent_leftovers WHERE image = $1", image)
	return err
}

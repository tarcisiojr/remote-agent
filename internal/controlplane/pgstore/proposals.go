package pgstore

import (
	"context"

	cp "remote-agents/internal/controlplane"
)

func (s *Store) PutProposal(ctx context.Context, p cp.BlueprintProposal) error {
	_, err := s.pool.Exec(ctx, `INSERT INTO blueprint_proposals (sandbox_id, id, name, description, context, setup,
			blueprint_id, base_version, devcontainer, dockerfile)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
		ON CONFLICT (sandbox_id) DO UPDATE SET id = EXCLUDED.id, name = EXCLUDED.name,
			description = EXCLUDED.description, context = EXCLUDED.context, setup = EXCLUDED.setup,
			blueprint_id = EXCLUDED.blueprint_id, base_version = EXCLUDED.base_version,
			devcontainer = EXCLUDED.devcontainer, dockerfile = EXCLUDED.dockerfile, created_at = now()`,
		p.SandboxID, p.ID, p.Name, p.Description, p.Context, p.Setup, p.BlueprintID, p.BaseVersion, p.Devcontainer, p.Dockerfile)
	return mapErr(err)
}

func (s *Store) ListProposals(ctx context.Context, ownerID string) ([]cp.BlueprintProposal, error) {
	rows, err := s.pool.Query(ctx, `SELECT p.id, p.sandbox_id, p.name, p.description, p.context, p.setup,
		p.blueprint_id, p.base_version, p.devcontainer, p.dockerfile, p.created_at
		FROM blueprint_proposals p JOIN sandboxes s ON s.id = p.sandbox_id
		WHERE s.owner_id::text = $1 ORDER BY p.created_at, p.id`, ownerID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []cp.BlueprintProposal{}
	for rows.Next() {
		var p cp.BlueprintProposal
		if err := rows.Scan(&p.ID, &p.SandboxID, &p.Name, &p.Description, &p.Context, &p.Setup,
			&p.BlueprintID, &p.BaseVersion, &p.Devcontainer, &p.Dockerfile, &p.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *Store) DeleteProposal(ctx context.Context, id string) error {
	tag, err := s.pool.Exec(ctx, "DELETE FROM blueprint_proposals WHERE id = $1", id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return cp.ErrNotFound
	}
	return nil
}

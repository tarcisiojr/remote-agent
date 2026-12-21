-- Agentes cadastrados pelo administrador (um launcher da empresa, um client
-- novo), somados aos que vêm com a plataforma.
CREATE TABLE custom_agents (
    id         text PRIMARY KEY,
    agent      jsonb NOT NULL,
    updated_at timestamptz NOT NULL DEFAULT now()
);

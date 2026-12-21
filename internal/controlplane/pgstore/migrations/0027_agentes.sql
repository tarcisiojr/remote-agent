-- Agentes homologados pelo administrador. Uma linha só; sem ela, valem os da
-- instalação (todos, com o Claude Code como padrão).
CREATE TABLE platform_agents (
    id         boolean PRIMARY KEY DEFAULT true CHECK (id),
    settings   jsonb NOT NULL,
    updated_at timestamptz NOT NULL DEFAULT now()
);

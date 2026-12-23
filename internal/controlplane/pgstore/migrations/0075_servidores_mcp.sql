-- Servidores MCP da organização, de um time ou de uma pessoa. O valor dos cabeçalhos fica
-- só no cofre (ADR 0051).
CREATE TABLE mcp_servers (
    id          text PRIMARY KEY,
    level       text NOT NULL,
    owner_id    uuid REFERENCES users (id) ON DELETE CASCADE,
    team_id     text REFERENCES teams (id) ON DELETE CASCADE,
    name        text NOT NULL,
    description text NOT NULL,
    url         text NOT NULL,
    -- Só os nomes dos cabeçalhos que a plataforma acrescenta.
    headers     text[] NOT NULL DEFAULT '{}',
    -- As ferramentas permitidas; vazio são todas.
    tools       text[] NOT NULL DEFAULT '{}',
    enabled     boolean NOT NULL DEFAULT true,
    -- Se as tarefas sem ninguém por perto o recebem.
    unattended  boolean NOT NULL DEFAULT false,
    -- Se o cofre confirmou os cabeçalhos: uma gravação que parou no meio deixa a linha sem eles.
    ready       boolean NOT NULL DEFAULT false,
    -- O resumo de cada ferramenta quando alguém conferiu o servidor, e as que mudaram desde então.
    seen        jsonb NOT NULL DEFAULT '{}',
    changed     text[] NOT NULL DEFAULT '{}',
    -- Se alguém já foi avisado de que elas mudaram. Só um teste libera outro aviso.
    noticed     boolean NOT NULL DEFAULT false,
    -- Sobe a cada mudança salva, para uma pessoa não desfazer a de outra sem ver.
    version     integer NOT NULL DEFAULT 1,
    saved_by    uuid REFERENCES users (id) ON DELETE SET NULL,
    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT mcp_servers_titular CHECK (
        (level = 'organization' AND num_nonnulls(owner_id, team_id) = 0)
        OR (level = 'team' AND team_id IS NOT NULL AND owner_id IS NULL)
        OR (level = 'person' AND owner_id IS NOT NULL AND team_id IS NULL))
);
CREATE UNIQUE INDEX mcp_servers_nome ON mcp_servers (level, owner_id, team_id, name) NULLS NOT DISTINCT;
CREATE INDEX mcp_servers_time_idx ON mcp_servers (team_id) WHERE team_id IS NOT NULL;
CREATE INDEX mcp_servers_dono_idx ON mcp_servers (owner_id) WHERE owner_id IS NOT NULL;

-- Se o programa da sandbox conhece os servidores MCP: o de antes desta versão aplica o resto do
-- perfil sem dizer que os ignorou.
ALTER TABLE sandbox_profiles ADD COLUMN mcp boolean NOT NULL DEFAULT false;

-- Quem já escolheu as regras dos perfis fica com os limites de fábrica. Quem não aceita
-- skills pessoais também não passa a aceitar servidores pessoais sem escolher.
UPDATE organization SET profile_policy = profile_policy || jsonb_build_object(
    'personalMcp', coalesce(profile_policy -> 'personalSkills', 'false'), 'maxMcpServers', 10, 'maxMcpKb', 1024, 'mcpSeconds', 60)
    WHERE jsonb_typeof(profile_policy) = 'object';
UPDATE teams SET profile_policy = profile_policy || jsonb_build_object('personalMcp', coalesce(profile_policy -> 'personalSkills', 'false'))
    WHERE jsonb_typeof(profile_policy) = 'object';

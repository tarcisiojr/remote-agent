-- Instruções e skills da organização, dos times e das pessoas. Aditiva: sem
-- perfis, os agentes recebem o mesmo de antes.

-- Vazia, valem as regras padrão da plataforma. A do time só restringe.
ALTER TABLE organization ADD COLUMN profile_policy jsonb;
ALTER TABLE teams ADD COLUMN profile_policy jsonb;

CREATE TABLE profile_items (
    id       text PRIMARY KEY,
    level    text NOT NULL,
    team_id  text REFERENCES teams (id) ON DELETE CASCADE,
    owner_id uuid REFERENCES users (id) ON DELETE CASCADE,
    kind     text NOT NULL CHECK (kind IN ('instructions', 'skill')),
    name     text NOT NULL, -- o da versão em vigor
    enabled  boolean NOT NULL,
    required boolean NOT NULL,
    version  integer NOT NULL, -- a em vigor
    CHECK (CASE level
        WHEN 'organization' THEN team_id IS NULL AND owner_id IS NULL
        WHEN 'team' THEN team_id IS NOT NULL AND owner_id IS NULL
        WHEN 'person' THEN team_id IS NULL AND owner_id IS NOT NULL
        ELSE false END)
);
CREATE UNIQUE INDEX profile_items_nome ON profile_items (level, coalesce(team_id, owner_id::text, ''), kind, name);

CREATE TABLE profile_versions (
    item_id     text NOT NULL REFERENCES profile_items (id) ON DELETE CASCADE,
    version     integer NOT NULL,
    name        text NOT NULL,
    description text NOT NULL,
    commands    boolean NOT NULL,
    hash        text NOT NULL,
    size        integer NOT NULL,
    files       jsonb NOT NULL, -- conteúdo por caminho; só texto
    author_id   text NOT NULL,  -- fica mesmo se a pessoa sair
    saved_at    timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (item_id, version)
);

-- As skills do time ou da organização que a pessoa não quer.
CREATE TABLE profile_dismissals (
    user_id uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    item_id text NOT NULL REFERENCES profile_items (id) ON DELETE CASCADE,
    PRIMARY KEY (user_id, item_id)
);

-- O que cada sandbox buscou e o que aplicou.
CREATE TABLE sandbox_profiles (
    sandbox_id     text PRIMARY KEY REFERENCES sandboxes (id) ON DELETE CASCADE,
    offered_hash   text NOT NULL,
    offered_layers jsonb NOT NULL,
    applied_hash   text NOT NULL,
    applied_layers jsonb NOT NULL,
    error          text NOT NULL,
    applied_at     timestamptz,
    failure_audited_at timestamptz
);

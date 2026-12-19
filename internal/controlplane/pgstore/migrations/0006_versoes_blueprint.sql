-- Edições de blueprints (devcontainer.json e Dockerfile). Vale a versão mais
-- recente com status 'ready'. Não há chave estrangeira: os blueprints do
-- catálogo vêm de arquivos, não da tabela blueprints.
CREATE TABLE blueprint_versions (
    blueprint_id  text NOT NULL,
    version       integer NOT NULL,
    devcontainer  text NOT NULL,
    dockerfile    text NOT NULL DEFAULT '',
    image         text NOT NULL DEFAULT '',
    status        text NOT NULL,
    log           text NOT NULL DEFAULT '',
    author        text NOT NULL DEFAULT '',
    created_at    timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (blueprint_id, version)
);

-- O agente também pode propor mudanças num blueprint que já existe.
ALTER TABLE blueprint_proposals ADD COLUMN blueprint_id text NOT NULL DEFAULT '';
ALTER TABLE blueprint_proposals ADD COLUMN base_version integer NOT NULL DEFAULT 0;
ALTER TABLE blueprint_proposals ADD COLUMN devcontainer text NOT NULL DEFAULT '';
ALTER TABLE blueprint_proposals ADD COLUMN dockerfile text NOT NULL DEFAULT '';

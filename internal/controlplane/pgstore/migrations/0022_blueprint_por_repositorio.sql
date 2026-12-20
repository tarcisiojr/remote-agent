-- Blueprint criado pelo agente: vale só para o dono e para um repositório.
ALTER TABLE blueprints ADD COLUMN private boolean NOT NULL DEFAULT false;
ALTER TABLE blueprints ADD COLUMN repo text NOT NULL DEFAULT '';

-- O que o modo automático usa em cada repositório da pessoa.
CREATE TABLE repo_blueprints (
    owner_id     uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    repo         text NOT NULL,
    blueprint_id text NOT NULL,
    updated_at   timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (owner_id, repo)
);

-- O formulário já vinha com o padrão do catálogo marcado. No modo automático
-- ele continua valendo até um agente preparar algo melhor para o repositório.
-- Agendamentos ficam de fora: neles, trocar o blueprint começa outra conversa.
UPDATE triggers SET blueprint = 'auto' WHERE blueprint = 'linux-claude' AND provider <> 'schedule';

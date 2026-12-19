-- Blueprints propostos pelo agente, à espera da aprovação do dono da sandbox.
-- Uma proposta por sandbox: a nova substitui a anterior, com outro id, para
-- que ninguém aprove um conteúdo diferente do que leu.

CREATE TABLE blueprint_proposals (
    sandbox_id   text PRIMARY KEY REFERENCES sandboxes(id) ON DELETE CASCADE,
    id           text NOT NULL UNIQUE,
    name         text NOT NULL,
    description  text NOT NULL DEFAULT '',
    context      text NOT NULL DEFAULT '',
    created_at   timestamptz NOT NULL DEFAULT now()
);

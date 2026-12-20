-- O que o agente deve fazer ao receber um evento do gatilho.
ALTER TABLE triggers ADD COLUMN instructions text NOT NULL DEFAULT '';

-- Memória dos agentes: desligada até a pessoa ativar.
ALTER TABLE users ADD COLUMN memory_enabled boolean NOT NULL DEFAULT false;

-- Notas de aprendizado, vistas só pelos agentes da própria pessoa.
CREATE TABLE memories (
    id         text PRIMARY KEY,
    owner_id   uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    repo       text NOT NULL DEFAULT '', -- servidor/grupo/projeto; vazio vale para todos
    title      text NOT NULL,
    summary    text NOT NULL,
    content    text NOT NULL,
    by_agent   boolean NOT NULL,
    sandbox_id text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX memories_titulo ON memories (owner_id, repo, lower(title));

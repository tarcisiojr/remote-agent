-- Cópia do workspace recém-clonado: a próxima sandbox do mesmo repositório parte
-- dela. É por pessoa, porque cada uma tem os próprios acessos.
CREATE TABLE repo_bases (
    volume       text PRIMARY KEY,
    owner_id     uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    repo         text NOT NULL,
    blueprint_id text NOT NULL,
    created_at   timestamptz NOT NULL,
    used_at      timestamptz NOT NULL
);

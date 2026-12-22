-- Várias contas de código por pessoa. O token de cada uma fica só no cofre.
CREATE TABLE git_connections (
    id         text PRIMARY KEY,
    owner_id   uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    provider   text NOT NULL,
    name       text NOT NULL,
    base_url   text NOT NULL,
    username   text NOT NULL,
    scopes     text[] NOT NULL DEFAULT '{}',
    is_default boolean NOT NULL DEFAULT false,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX git_connections_nome ON git_connections (owner_id, lower(name));
-- No máximo uma conta padrão por servidor.
CREATE UNIQUE INDEX git_connections_padrao ON git_connections (owner_id, base_url) WHERE is_default;

-- A conta que a sandbox e o gatilho usam sempre. Sem chave estrangeira de
-- propósito: apagada a conta, o id fica, e a plataforma pede outra em vez de
-- escolher sozinha. Vazio, nos registros antigos, é a regra automática.
ALTER TABLE sandboxes ADD COLUMN connection_id text NOT NULL DEFAULT '';
ALTER TABLE triggers ADD COLUMN connection_id text NOT NULL DEFAULT '';

-- As contas de quem já usa a plataforma estão no cofre, num formato antigo. O
-- control plane as importa ao iniciar e tira a marca quando termina.
ALTER TABLE users ADD COLUMN git_import_pending boolean NOT NULL DEFAULT false;
UPDATE users SET git_import_pending = true;

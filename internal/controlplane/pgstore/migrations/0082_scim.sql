-- O provedor de login avisa por SCIM quem entrou, mudou ou saiu (ADR 0059).
-- provider é "sso", o login da instalação, ou o id de login_providers, como em login_groups.
CREATE TABLE directories (
    provider       text PRIMARY KEY,
    enabled        boolean NOT NULL DEFAULT false,
    claim          text NOT NULL DEFAULT 'sub', -- o campo do ID token que traz o externalId
    max_blocks     integer NOT NULL DEFAULT 10, -- desligamentos por hora; 0 não limita
    issuer         text NOT NULL DEFAULT '', -- o endereço do provedor quando isto foi guardado
    last_change_at timestamptz,
    problem        text NOT NULL DEFAULT '',
    problem_at     timestamptz
);

-- Os avisos e registros que não se repetem a cada pedido do provedor, por assunto.
CREATE TABLE directory_notices (
    provider text NOT NULL REFERENCES directories (provider) ON DELETE CASCADE,
    key      text NOT NULL,
    at       timestamptz NOT NULL,
    PRIMARY KEY (provider, key)
);

CREATE TABLE directory_tokens (
    id           text PRIMARY KEY,
    provider     text NOT NULL REFERENCES directories (provider) ON DELETE CASCADE,
    token_hash   text NOT NULL UNIQUE,
    hint         text NOT NULL,
    created_at   timestamptz NOT NULL,
    expires_at   timestamptz, -- nulo não vence
    last_used_at timestamptz
);

-- Quem o provedor mandou. O apagado fica, sem os dados da pessoa: o login dele é recusado.
CREATE TABLE directory_users (
    id          text PRIMARY KEY,
    provider    text NOT NULL REFERENCES directories (provider) ON DELETE CASCADE,
    external_id text NOT NULL,
    user_name   text NOT NULL,
    data        jsonb NOT NULL DEFAULT '{}', -- nome e e-mail, como vieram
    active      boolean NOT NULL,
    account_id  uuid REFERENCES users (id) ON DELETE SET NULL, -- nulo até um login provar de quem é
    conflict    boolean NOT NULL DEFAULT false, -- mais de uma conta tem o identificador
    restored    boolean NOT NULL DEFAULT false, -- de um backup: espera o provedor ou um login confirmar
    blocked_at  timestamptz, -- a última vez que um aviso desligou a conta; religar não apaga
    created_at  timestamptz NOT NULL,
    updated_at  timestamptz NOT NULL,
    deleted_at  timestamptz
);
CREATE UNIQUE INDEX directory_users_external ON directory_users (provider, external_id) WHERE deleted_at IS NULL;
CREATE UNIQUE INDEX directory_users_name ON directory_users (provider, lower(user_name)) WHERE deleted_at IS NULL;
CREATE UNIQUE INDEX directory_users_account ON directory_users (account_id) WHERE deleted_at IS NULL;
CREATE INDEX directory_users_blocked ON directory_users (provider, blocked_at);

-- O identificador que o último login de cada conta trouxe, quando não é o sub.
CREATE TABLE directory_logins (
    provider    text NOT NULL REFERENCES directories (provider) ON DELETE CASCADE,
    account_id  uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    external_id text NOT NULL,
    PRIMARY KEY (provider, account_id)
);
CREATE INDEX directory_logins_external ON directory_logins (provider, external_id);

-- disabled continua dizendo se a pessoa está bloqueada; estas, por quem. Cada um só desfaz o seu.
ALTER TABLE users ADD COLUMN blocked_by_admin boolean NOT NULL DEFAULT false;
ALTER TABLE users ADD COLUMN blocked_by_provider boolean NOT NULL DEFAULT false;
UPDATE users SET blocked_by_admin = true WHERE disabled;

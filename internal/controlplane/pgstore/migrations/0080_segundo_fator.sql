-- O segundo fator das contas próprias (ADR 0057). A chave fica no cofre, com o id daqui.
CREATE TABLE second_factors (
    id             text PRIMARY KEY,
    user_id        uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    kind           text NOT NULL,
    created_at     timestamptz NOT NULL,
    confirmed_at   timestamptz,               -- vazio, a pessoa ainda não provou que o tem
    replaces       text NOT NULL DEFAULT '',  -- o que a pessoa provou ter ao começar a ligar este
    last_step      bigint NOT NULL DEFAULT 0, -- o último código aceito: nenhum até ele serve de novo
    -- Os códigos errados desde o começo de cada janela; um certo zera as duas.
    hour_failures  integer NOT NULL DEFAULT 0,
    hour_since     timestamptz,
    day_failures   integer NOT NULL DEFAULT 0,
    day_since      timestamptz
);
-- De cada tipo, um que vale e um por confirmar.
CREATE UNIQUE INDEX second_factors_em_uso ON second_factors (user_id, kind) WHERE confirmed_at IS NOT NULL;
CREATE UNIQUE INDEX second_factors_por_confirmar ON second_factors (user_id, kind) WHERE confirmed_at IS NULL;

CREATE TABLE recovery_codes (
    user_id   uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    code_hash text NOT NULL,
    PRIMARY KEY (user_id, code_hash)
);

-- A senha estava certa, e falta o segundo fator: ainda não é um login.
CREATE TABLE login_steps (
    token_hash    text PRIMARY KEY,
    user_id       uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    setup         boolean NOT NULL,
    password_hash text NOT NULL DEFAULT '', -- a senha nova de quem entrou com a provisória
    attempts      integer NOT NULL DEFAULT 0,
    expires_at    timestamptz NOT NULL
);
CREATE INDEX login_steps_pessoa ON login_steps (user_id);

-- Os logins de antes foram feitos só com a senha.
ALTER TABLE web_sessions ADD COLUMN second_factor boolean NOT NULL DEFAULT false;

-- O que cada provedor precisa provar no ID token; vazio, nada.
ALTER TABLE login_providers ADD COLUMN require_acr text[] NOT NULL DEFAULT '{}';
ALTER TABLE login_providers ADD COLUMN require_amr text[] NOT NULL DEFAULT '{}';

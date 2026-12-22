-- Tokens pessoais da API. Aditiva: nascem desligados, e o login pelo navegador
-- não muda.

-- Uma linha só. Sem ela, vale o padrão da plataforma.
CREATE TABLE api_token_policy (
    id       boolean PRIMARY KEY DEFAULT true CHECK (id),
    enabled  boolean NOT NULL,
    max_days integer NOT NULL CHECK (max_days > 0)
);

CREATE TABLE api_tokens (
    id           text PRIMARY KEY,
    owner_id     uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    name         text NOT NULL,
    token_hash   text NOT NULL UNIQUE, -- SHA-256; o valor não é guardado
    hint         text NOT NULL,        -- os 4 últimos caracteres
    scopes       text[] NOT NULL,
    created_at   timestamptz NOT NULL,
    expires_at   timestamptz NOT NULL,
    last_used_at timestamptz
);
CREATE UNIQUE INDEX api_tokens_nome ON api_tokens (owner_id, lower(name));

-- Com qual token a ação foi feita. O nome fica, mesmo depois de revogado.
ALTER TABLE audit_log ADD COLUMN token_id text NOT NULL DEFAULT '', ADD COLUMN token_name text NOT NULL DEFAULT '';

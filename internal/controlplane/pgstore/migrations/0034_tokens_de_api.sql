-- Tokens pessoais da API. Aditiva: nascem desligados, e o login pelo navegador
-- não muda.

-- Uma linha só. Sem ela, vale o padrão da plataforma.
CREATE TABLE api_token_policy (
    id       boolean PRIMARY KEY DEFAULT true CHECK (id),
    enabled  boolean NOT NULL,
    max_days integer NOT NULL CHECK (max_days > 0),
    login_days integer NOT NULL CHECK (login_days >= 0) -- 0 não exige login recente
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

-- Quando um provedor de login reconheceu a pessoa pela última vez. Quem está
-- com o navegador aberto entrou 12 horas antes de o login vencer; dos outros não
-- se sabe, e um token deles só vale depois que entrarem.
ALTER TABLE users ADD COLUMN last_login_at timestamptz;
UPDATE users SET last_login_at = w.at
FROM (SELECT user_id, max(expires_at) - interval '12 hours' AS at FROM web_sessions GROUP BY user_id) w
WHERE w.user_id = users.id AND users.subject NOT LIKE 'local|%';

-- Com qual token a ação foi feita. O nome fica, mesmo depois de revogado.
ALTER TABLE audit_log ADD COLUMN token_id text NOT NULL DEFAULT '', ADD COLUMN token_name text NOT NULL DEFAULT '';

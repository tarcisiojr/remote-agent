-- Contas próprias da plataforma e controle de acesso. As pessoas que já existem
-- vieram do SSO da instalação, que define o papel delas.
ALTER TABLE users
    ADD COLUMN password_hash text NOT NULL DEFAULT '',
    ADD COLUMN must_change_password boolean NOT NULL DEFAULT false,
    ADD COLUMN disabled boolean NOT NULL DEFAULT false,
    ADD COLUMN external_role boolean NOT NULL DEFAULT true;

-- Provedores cadastrados pelo administrador. O segredo do client fica no cofre.
CREATE TABLE login_providers (
    id         text PRIMARY KEY,
    name       text NOT NULL,
    kind       text NOT NULL CHECK (kind IN ('google', 'oidc')),
    issuer_url text NOT NULL,
    client_id  text NOT NULL,
    allowed    text[] NOT NULL DEFAULT '{}',
    admin_role text NOT NULL DEFAULT '',
    enabled    boolean NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now()
);

-- Uma linha só.
CREATE TABLE login_settings (
    id            boolean PRIMARY KEY DEFAULT true CHECK (id),
    local_enabled boolean NOT NULL
);
INSERT INTO login_settings (local_enabled) VALUES (false);

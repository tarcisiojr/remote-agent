-- Aplicações OAuth que quem administra cadastra em cada servidor de código. O segredo
-- fica no cofre. Uma por servidor: a pessoa não teria como escolher entre duas.
CREATE TABLE code_apps (
    id         text PRIMARY KEY,
    provider   text NOT NULL,
    base_url   text NOT NULL UNIQUE,
    client_id  text NOT NULL,
    -- O nome do GitHub App no endereço dele, para o link de instalação.
    slug       text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);

-- De onde vem a credencial da conta. Aditiva: as que existem seguem com o token pessoal.
-- app_id não tem chave estrangeira de propósito: apagada a aplicação, a conta fica e pede
-- outra autorização. reconnect diz por que ela precisa de uma; vazio, não precisa.
ALTER TABLE git_connections
    ADD COLUMN auth      text NOT NULL DEFAULT 'token',
    ADD COLUMN app_id    text NOT NULL DEFAULT '',
    ADD COLUMN reconnect text NOT NULL DEFAULT '',
    ADD CONSTRAINT git_connections_credencial CHECK (auth = 'token' AND app_id = '' AND reconnect = '' OR auth = 'oauth' AND app_id <> '');

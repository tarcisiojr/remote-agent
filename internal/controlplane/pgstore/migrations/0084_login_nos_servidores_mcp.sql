-- Servidores MCP com o login de cada pessoa (ADR 0061). Os tokens e o segredo do client ficam
-- só no cofre.
ALTER TABLE mcp_servers
    ADD COLUMN auth      text NOT NULL DEFAULT 'headers' CHECK (auth IN ('headers', 'oauth')),
    ADD COLUMN scopes    text[] NOT NULL DEFAULT '{}',
    ADD COLUMN client_id text NOT NULL DEFAULT '',
    -- O segredo do client está no cofre, ou deveria: sem ele, é preciso informá-lo de novo.
    ADD COLUMN has_secret     boolean NOT NULL DEFAULT false,
    -- O servidor de login que quem cuida deste aprovou; vazio, ninguém se conecta. Com ele, o
    -- endereço da página de login e, se o acesso vale para mais que este servidor, para o quê.
    ADD COLUMN issuer         text NOT NULL DEFAULT '',
    ADD COLUMN login_host     text NOT NULL DEFAULT '',
    ADD COLUMN login_resource text NOT NULL DEFAULT '',
    -- Por que os logins não se renovam, quando só quem cuida do servidor resolve.
    ADD COLUMN login_problem  text NOT NULL DEFAULT '';

CREATE TABLE mcp_logins (
    id         text PRIMARY KEY,
    server_id  text NOT NULL REFERENCES mcp_servers (id) ON DELETE CASCADE,
    user_id    uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    -- O endereço e o servidor de login de quando a pessoa autorizou: para outros, não vale.
    url        text NOT NULL,
    issuer     text NOT NULL,
    scopes     text[] NOT NULL DEFAULT '{}',
    wanted     text[] NOT NULL DEFAULT '{}',
    -- Por que ela precisa autorizar de novo; vazio, não precisa.
    reconnect  text NOT NULL DEFAULT '',
    -- Quando o acesso acaba, se não há como renová-lo.
    ends_at    timestamptz,
    -- A escolha da pessoa de usá-la nas tarefas sem ninguém por perto.
    unattended boolean NOT NULL DEFAULT false,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (server_id, user_id)
);
CREATE INDEX mcp_logins_pessoa ON mcp_logins (user_id);

-- A regra nasce desligada na organização. O time que já escolheu as dele segue a organização
-- nesta, como o que ainda não escolheu.
UPDATE teams SET profile_policy = profile_policy || '{"mcpLogins": true}' WHERE jsonb_typeof(profile_policy) = 'object';

-- Quem acompanha a sessão de outra pessoa. Aditiva: sem linhas aqui, cada
-- sessão continua só do dono. A política fica no jsonb da organização e dos
-- times, e ausente é o padrão.
CREATE TABLE session_shares (
    id         text PRIMARY KEY,
    sandbox_id text NOT NULL REFERENCES sandboxes (id) ON DELETE CASCADE,
    session    text NOT NULL,
    owner_id   uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    user_id    uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    -- O time que liga os dois; nulo só quando a organização deixa convidar de
    -- fora. Se um deles sai do time, o convite acaba, e voltar não o refaz.
    team_id    text,
    level      text NOT NULL CHECK (level IN ('watch')),
    created_at timestamptz NOT NULL,
    expires_at timestamptz NOT NULL,
    -- Quando a sessão nasceu, no relógio da sandbox: o nome se repete, e o
    -- convite não passa para a sessão seguinte.
    session_created_at timestamptz NOT NULL,
    -- Se o dono convidou a pessoa, e não só o time dela: quem administra a
    -- plataforma só entra assim.
    by_name    boolean NOT NULL,
    UNIQUE (sandbox_id, session, user_id),
    CHECK (owner_id <> user_id),
    CONSTRAINT session_shares_convidado_time FOREIGN KEY (team_id, user_id) REFERENCES team_members (team_id, user_id) ON DELETE CASCADE,
    CONSTRAINT session_shares_dono_time FOREIGN KEY (team_id, owner_id) REFERENCES team_members (team_id, user_id) ON DELETE CASCADE
);
CREATE INDEX session_shares_convidado ON session_shares (user_id);
CREATE INDEX session_shares_convidado_time_idx ON session_shares (team_id, user_id) WHERE team_id IS NOT NULL;
CREATE INDEX session_shares_dono_time_idx ON session_shares (team_id, owner_id) WHERE team_id IS NOT NULL;

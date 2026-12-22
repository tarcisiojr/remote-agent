-- Trabalho oferecido a outra pessoa. Aditiva. Só fica aqui o que espera resposta: a
-- resposta apaga a linha, e o texto com ela.
CREATE TABLE handoffs (
    id         text PRIMARY KEY,
    sandbox_id text NOT NULL UNIQUE REFERENCES sandboxes (id) ON DELETE CASCADE,
    owner_id   uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    user_id    uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    -- O time que liga os dois; nulo só quando a organização deixa passar para fora.
    team_id    text,
    title      text NOT NULL,
    branch     text NOT NULL,
    commit_id  text NOT NULL, -- a ponta que o dono viu
    summary    text NOT NULL,
    created_at timestamptz NOT NULL,
    expires_at timestamptz NOT NULL,
    CHECK (owner_id <> user_id),
    CONSTRAINT handoffs_destino_time FOREIGN KEY (team_id, user_id) REFERENCES team_members (team_id, user_id) ON DELETE CASCADE,
    CONSTRAINT handoffs_dono_time FOREIGN KEY (team_id, owner_id) REFERENCES team_members (team_id, user_id) ON DELETE CASCADE
);
CREATE INDEX handoffs_destino ON handoffs (user_id);
CREATE INDEX handoffs_destino_time_idx ON handoffs (team_id, user_id) WHERE team_id IS NOT NULL;
CREATE INDEX handoffs_dono_time_idx ON handoffs (team_id, owner_id) WHERE team_id IS NOT NULL;

-- O resumo com que uma sandbox nasceu, se veio de outra pessoa. É da sandbox nova.
CREATE TABLE sandbox_briefs (
    sandbox_id text PRIMARY KEY REFERENCES sandboxes (id) ON DELETE CASCADE,
    from_id    uuid REFERENCES users (id) ON DELETE SET NULL,
    from_name  text NOT NULL,
    text       text NOT NULL,
    created_at timestamptz NOT NULL
);

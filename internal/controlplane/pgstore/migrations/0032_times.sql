-- Organização, times e papéis. Aditiva: sem time, cada recurso continua
-- pessoal, e ninguém passa a alcançar mais nem menos do que alcançava.

-- Uma linha só: há uma organização por instalação.
CREATE TABLE organization (
    id     boolean PRIMARY KEY DEFAULT true CHECK (id),
    name   text NOT NULL,
    policy jsonb NOT NULL
);
INSERT INTO organization (name, policy) VALUES ('Organização', '{"maintainersEdit": false}');

CREATE TABLE teams (
    id         text PRIMARY KEY,
    name       text NOT NULL,
    policy     jsonb NOT NULL, -- só restringe a da organização
    created_at timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX teams_nome ON teams (lower(name));

CREATE TABLE team_members (
    team_id  text NOT NULL REFERENCES teams (id) ON DELETE CASCADE,
    user_id  uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    role     text NOT NULL CHECK (role IN ('maintainer', 'member')),
    added_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (team_id, user_id)
);
CREATE INDEX team_members_pessoa ON team_members (user_id);

ALTER TABLE users DROP CONSTRAINT users_role_check;
ALTER TABLE users ADD CONSTRAINT users_role_check CHECK (role IN ('admin', 'auditor', 'dev'));

-- Só quem é do time põe um recurso nele. Sem o time, ou sem a pessoa nele, o
-- recurso volta a ser pessoal do dono.
ALTER TABLE sandboxes ADD COLUMN team_id text,
    ADD CONSTRAINT sandboxes_time FOREIGN KEY (team_id, owner_id) REFERENCES team_members (team_id, user_id) ON DELETE SET NULL (team_id);
ALTER TABLE triggers ADD COLUMN team_id text,
    ADD CONSTRAINT triggers_time FOREIGN KEY (team_id, owner_id) REFERENCES team_members (team_id, user_id) ON DELETE SET NULL (team_id);
ALTER TABLE memories ADD COLUMN team_id text,
    ADD CONSTRAINT memories_time FOREIGN KEY (team_id, owner_id) REFERENCES team_members (team_id, user_id) ON DELETE SET NULL (team_id);
-- created_by é texto (o catálogo não tem dono): a saída da pessoa é tratada
-- por quem a tira do time.
ALTER TABLE blueprints ADD COLUMN team_id text REFERENCES teams (id) ON DELETE SET NULL;
-- De qual time veio o workspace ('*': de mais de um). Fica mesmo sem o time e
-- sem o blueprint: uma cópia nunca fica mais aberta do que a origem.
ALTER TABLE blueprints ADD COLUMN origin_team text NOT NULL DEFAULT '';
ALTER TABLE sandboxes ADD COLUMN origin_team text NOT NULL DEFAULT '';

CREATE INDEX sandboxes_time_idx ON sandboxes (team_id, owner_id) WHERE team_id IS NOT NULL;
CREATE INDEX triggers_time_idx ON triggers (team_id, owner_id) WHERE team_id IS NOT NULL;
CREATE INDEX memories_time_idx ON memories (team_id, owner_id) WHERE team_id IS NOT NULL;
CREATE INDEX blueprints_time_idx ON blueprints (team_id) WHERE team_id IS NOT NULL;

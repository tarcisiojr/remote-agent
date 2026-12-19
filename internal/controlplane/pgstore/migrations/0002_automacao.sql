-- Automação: gatilhos de eventos externos e tarefas autônomas.

CREATE TABLE triggers (
    id               text PRIMARY KEY,
    owner_id         uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    repo_url         text NOT NULL,
    label            text NOT NULL,
    blueprint        text NOT NULL,
    permission_mode  text NOT NULL,
    secret_hash      text NOT NULL,
    created_at       timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX triggers_owner_idx ON triggers (owner_id);

CREATE TABLE tasks (
    id          text PRIMARY KEY,
    trigger_id  text NOT NULL REFERENCES triggers(id) ON DELETE CASCADE,
    owner_id    uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    sandbox_id  text NOT NULL DEFAULT '',
    session     text NOT NULL DEFAULT '',
    project     text NOT NULL,
    issue_iid   integer NOT NULL,
    issue_url   text NOT NULL DEFAULT '',
    title       text NOT NULL DEFAULT '',
    branch      text NOT NULL,
    state       text NOT NULL,
    detail      text NOT NULL DEFAULT '',
    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now(),
    UNIQUE (project, issue_iid)
);
CREATE INDEX tasks_branch_idx ON tasks (project, branch);

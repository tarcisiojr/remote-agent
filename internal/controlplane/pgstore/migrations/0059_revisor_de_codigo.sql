-- O revisor de MRs e PRs de cada gatilho de repositório; nulo, desligado.
ALTER TABLE triggers ADD COLUMN review jsonb;

-- Uma linha por MR do repositório, e não por gatilho nem por push: é o que impede duas
-- revisões da mesma ponta.
CREATE TABLE reviews (
    id         text PRIMARY KEY,
    repo       text NOT NULL,
    iid        integer NOT NULL,
    trigger_id text NOT NULL REFERENCES triggers (id) ON DELETE CASCADE ON UPDATE CASCADE,
    state      text NOT NULL CHECK (state IN ('waiting', 'starting', 'running', 'publishing', 'done', 'failed')),
    head       text NOT NULL,
    reviewed   text NOT NULL,
    sandbox_id text NOT NULL,
    deadline   timestamptz,
    version    integer NOT NULL,
    data       jsonb NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (repo, iid)
);
CREATE INDEX reviews_open ON reviews (created_at) WHERE state NOT IN ('done', 'failed');
CREATE INDEX reviews_by_trigger ON reviews (trigger_id, updated_at DESC);

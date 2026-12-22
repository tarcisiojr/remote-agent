-- Uso da plataforma: quanto tempo cada sandbox ficou ligada, com quais recursos,
-- e as sessões e tarefas de cada período. Aditiva. As tabelas não têm chave
-- estrangeira de propósito: o histórico sobrevive à exclusão da sandbox, do time
-- e do gatilho. Nada do passado é preenchido: usage_clock.since diz desde quando
-- se mede.

-- O que a sandbox reserva enquanto ligada; 0 é "ainda não se sabe".
ALTER TABLE sandboxes
    ADD COLUMN cpus      integer NOT NULL DEFAULT 0,
    ADD COLUMN memory_mb integer NOT NULL DEFAULT 0;

-- Um trecho é um intervalo em que a sandbox ficou ligada com o mesmo time, a
-- mesma origem e os mesmos recursos. Mudou um deles, começa outro.
CREATE TABLE usage_runs (
    id         bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    sandbox_id text NOT NULL,
    owner_id   text NOT NULL,
    team_id    text NOT NULL DEFAULT '',
    kind       text NOT NULL CHECK (kind IN ('person', 'task', 'reserve')),
    cpus       integer NOT NULL,
    memory_mb  integer NOT NULL,
    started_at timestamptz NOT NULL,
    ended_at   timestamptz, -- nulo: continua ligada
    CHECK (ended_at >= started_at)
);
CREATE UNIQUE INDEX usage_runs_aberto ON usage_runs (sandbox_id) WHERE ended_at IS NULL;
CREATE INDEX usage_runs_fim ON usage_runs (ended_at);
CREATE INDEX usage_runs_time ON usage_runs (team_id, started_at);
CREATE INDEX usage_runs_dono ON usage_runs (owner_id, started_at);

-- O nome da sessão não é guardado: pode ser texto da pessoa.
CREATE TABLE usage_sessions (
    id         bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    sandbox_id text NOT NULL,
    owner_id   text NOT NULL,
    team_id    text NOT NULL DEFAULT '',
    agent      text NOT NULL,
    mode       text NOT NULL,
    opened_at  timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX usage_sessions_quando ON usage_sessions (opened_at);

CREATE TABLE usage_tasks (
    task_id    text PRIMARY KEY,
    owner_id   text NOT NULL,
    team_id    text NOT NULL DEFAULT '',
    state      text NOT NULL,
    created_at timestamptz NOT NULL
);
CREATE INDEX usage_tasks_quando ON usage_tasks (created_at);

-- Uma linha só. beat_at é a última vez que o control plane estava no ar: é onde
-- termina o trecho de quem caiu junto com ele.
CREATE TABLE usage_clock (
    one     boolean PRIMARY KEY DEFAULT true CHECK (one),
    since   timestamptz NOT NULL DEFAULT now(),
    beat_at timestamptz NOT NULL DEFAULT now()
);
INSERT INTO usage_clock DEFAULT VALUES;

-- As que já estão ligadas contam a partir de agora; os recursos delas são
-- completados quando o control plane sobe.
INSERT INTO usage_runs (sandbox_id, owner_id, team_id, kind, cpus, memory_mb, started_at)
SELECT id, owner_id::text, coalesce(team_id, ''),
       CASE WHEN pool <> '' THEN 'reserve' WHEN origin_task <> '' THEN 'task' ELSE 'person' END, 0, 0, now()
FROM sandboxes WHERE state = 'running';

-- Como cada blueprint é mantido. Aditiva: sem linha, nada acontece. Sem chave
-- estrangeira para blueprints, porque os do catálogo não estão no banco.
CREATE TABLE blueprint_upkeep (
    blueprint_id    text PRIMARY KEY,
    test            boolean NOT NULL DEFAULT false,
    refresh         boolean NOT NULL DEFAULT false,
    cron            text NOT NULL DEFAULT '',
    time_zone       text NOT NULL DEFAULT '',
    next_run_at     timestamptz,
    on_fix          boolean NOT NULL DEFAULT false,
    -- A pessoa cuja conta e cujos limites as atualizações usam.
    responsible_id  uuid REFERENCES users (id) ON DELETE SET NULL,
    -- O resumo dos arquivos que ela aceitou rodar assim. Se outra pessoa os muda, a
    -- atualização para até ela confirmar.
    approved_source text NOT NULL DEFAULT '',
    repo_url        text NOT NULL DEFAULT '',
    repo_branch     text NOT NULL DEFAULT '',
    connection_id   text NOT NULL DEFAULT '',
    paused_reason   text NOT NULL DEFAULT '',
    updated_at      timestamptz NOT NULL DEFAULT now(),
    CHECK (NOT refresh OR test)
);

-- Cada rodada: um teste pedido ao salvar ou uma atualização.
CREATE TABLE blueprint_runs (
    id             text PRIMARY KEY,
    blueprint_id   text NOT NULL,
    kind           text NOT NULL,             -- test | image | workspace
    reason         text NOT NULL,             -- edit | schedule | fix | manual
    fix_digest     text NOT NULL DEFAULT '',  -- a imagem que motivou, em fix
    state          text NOT NULL,
    state_at       timestamptz NOT NULL,      -- desde quando está nele
    version        int NOT NULL DEFAULT 0,
    responsible_id text NOT NULL,
    -- O que o teste lê e com que conta, como eram quando a rodada nasceu.
    repo_url       text NOT NULL DEFAULT '',
    repo_branch    text NOT NULL DEFAULT '',
    connection_id  text NOT NULL DEFAULT '',
    sandbox_id     text NOT NULL DEFAULT '',
    attempts       int NOT NULL DEFAULT 0,    -- sandboxes de teste que caíram
    commit_sha     text NOT NULL DEFAULT '',
    error          text NOT NULL DEFAULT '',
    log            text NOT NULL DEFAULT '',  -- até 64 KiB, o fim
    created_at     timestamptz NOT NULL,
    started_at     timestamptz,
    finished_at    timestamptz
);
CREATE UNIQUE INDEX blueprint_runs_active ON blueprint_runs (blueprint_id) WHERE finished_at IS NULL;
CREATE INDEX blueprint_runs_recent ON blueprint_runs (blueprint_id, created_at DESC);

ALTER TABLE blueprint_versions
    ADD COLUMN needs_test boolean NOT NULL DEFAULT false,
    ADD COLUMN automatic  boolean NOT NULL DEFAULT false;

-- Os comandos do teste, nos blueprints salvos e copiados: nos editados, eles ficam no
-- devcontainer.json da versão.
ALTER TABLE blueprints ADD COLUMN checks text[] NOT NULL DEFAULT '{}';

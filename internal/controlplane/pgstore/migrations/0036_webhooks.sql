-- Webhooks de saída. Aditiva: nascem desligados, e nada é gravado na fila até o
-- administrador os ligar.

-- Uma linha só. Sem ela, vale o padrão da plataforma: desligados.
CREATE TABLE webhook_policy (
    id      boolean PRIMARY KEY DEFAULT true CHECK (id),
    enabled boolean NOT NULL,
    hosts   text[] NOT NULL -- destinos aceitos; vazio aceita qualquer um
);

CREATE TABLE webhooks (
    id                text PRIMARY KEY,
    owner_id          uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    scope             text NOT NULL CHECK (scope IN ('personal', 'team', 'organization')),
    -- Sem o time, o webhook dele não recebe mais nada; quem o criou o apaga.
    team_id           text REFERENCES teams (id) ON DELETE SET NULL,
    name              text NOT NULL,
    url               text NOT NULL,
    host              text NOT NULL,
    events            text[] NOT NULL,
    state             text NOT NULL CHECK (state IN ('active', 'paused', 'failed', 'gone')),
    failing_since     timestamptz,
    last_delivered_at timestamptz,
    created_at        timestamptz NOT NULL
);
CREATE INDEX webhooks_dono ON webhooks (owner_id);

-- A fila e o histórico: uma linha por evento e webhook, gravada na transação da
-- mudança que causou o evento.
CREATE TABLE webhook_deliveries (
    id              text PRIMARY KEY,
    webhook_id      text NOT NULL REFERENCES webhooks (id) ON DELETE CASCADE,
    event_id        text NOT NULL,
    type            text NOT NULL,
    body            text NOT NULL,
    -- O recurso do evento: na hora da entrega, confere-se se ele ainda está ao
    -- alcance de quem criou o webhook.
    owner_id        text NOT NULL,
    team_id         text NOT NULL,
    sandbox_id      text NOT NULL,
    trigger_id      text NOT NULL, -- o gatilho da tarefa; vazio nos outros eventos
    manual          boolean NOT NULL DEFAULT false, -- ping ou reenvio
    status          text NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'delivered', 'failed', 'discarded')),
    attempts        integer NOT NULL DEFAULT 0,
    next_attempt_at timestamptz NOT NULL,
    -- Até quando a entrega é de quem a pegou. Se ele morrer, outro a pega depois.
    lease_until     timestamptz,
    last_attempt_at timestamptz,
    status_code     integer NOT NULL DEFAULT 0,
    duration_ms     integer NOT NULL DEFAULT 0,
    error           text NOT NULL DEFAULT '',
    created_at      timestamptz NOT NULL
);
-- O mesmo evento chega uma vez a cada webhook, por mais que se repita a emissão.
CREATE UNIQUE INDEX webhook_deliveries_evento ON webhook_deliveries (webhook_id, event_id) WHERE NOT manual;
CREATE INDEX webhook_deliveries_fila ON webhook_deliveries (next_attempt_at) WHERE status = 'pending';
CREATE INDEX webhook_deliveries_historico ON webhook_deliveries (webhook_id, created_at DESC, id DESC);

-- O último time do que foi apagado: sem ele, um evento na fila iria a um time de
-- que o recurso já tinha saído.
CREATE TABLE webhook_last_teams (
    id      text PRIMARY KEY, -- da sandbox ou do gatilho
    team_id text NOT NULL,    -- vazio se era só da pessoa
    gone_at timestamptz NOT NULL DEFAULT now()
);

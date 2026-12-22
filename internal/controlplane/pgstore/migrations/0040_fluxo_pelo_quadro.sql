-- Acompanhar as tarefas pelo quadro do git: qual quadro, a coluna de cada etapa e
-- o que falta mover. Aditiva: sem fluxo, um gatilho funciona como antes.
ALTER TABLE triggers ADD COLUMN flow jsonb;
ALTER TABLE triggers ADD COLUMN flow_error text NOT NULL DEFAULT '';

CREATE TABLE flow_cards (
    trigger_id text NOT NULL REFERENCES triggers (id) ON DELETE CASCADE,
    issue_iid  integer NOT NULL,
    seen       text NOT NULL,
    seen_at    timestamptz NOT NULL,
    closed     boolean NOT NULL,
    stage      text NOT NULL,
    want       text NOT NULL,
    tries      integer NOT NULL,
    next_try   timestamptz NOT NULL,
    paused     boolean NOT NULL,
    change     boolean NOT NULL,
    disputes   integer NOT NULL,
    ending     boolean NOT NULL,
    PRIMARY KEY (trigger_id, issue_iid)
);
CREATE INDEX flow_cards_due ON flow_cards (next_try) WHERE want <> '';

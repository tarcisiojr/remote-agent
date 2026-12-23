-- Por quantos dias ficam os registros que a plataforma guarda; 0 guarda sempre.
-- Aditiva: sem a linha, vale o padrão, que é o de antes.
CREATE TABLE data_retention (
    one        boolean PRIMARY KEY DEFAULT true CHECK (one),
    audit_days integer NOT NULL CHECK (audit_days >= 0),
    task_days  integer NOT NULL CHECK (task_days >= 0),
    usage_days integer NOT NULL CHECK (usage_days >= 0),
    revision   bigint NOT NULL,
    updated_at timestamptz NOT NULL DEFAULT now()
);

-- A limpeza procura as tarefas pela última mudança.
CREATE INDEX tasks_mudanca ON tasks (updated_at);

-- O que faltou da auditoria no destino: desde quando, até quando (nulo com a cópia
-- parada) e quando isso foi contado à administração.
ALTER TABLE webhooks
    ADD COLUMN audit_gap_since timestamptz,
    ADD COLUMN audit_gap_until timestamptz,
    ADD COLUMN audit_told_at   timestamptz,
    -- Apagado pela pessoa, e só termina de entregar a auditoria que estava na fila.
    ADD COLUMN removed boolean NOT NULL DEFAULT false;

-- O destino que a auditoria deixou, dos registros que já estavam na fila. Vazio, vale
-- o do webhook.
ALTER TABLE webhook_deliveries
    ADD COLUMN last_url  text NOT NULL DEFAULT '',
    ADD COLUMN last_host text NOT NULL DEFAULT '';

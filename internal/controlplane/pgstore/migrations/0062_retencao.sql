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

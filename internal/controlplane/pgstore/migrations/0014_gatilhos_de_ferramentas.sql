-- Gatilhos de ferramentas (Grafana, Datadog e outras), sem issue nem, às vezes,
-- repositório. O último evento mostra à pessoa o que aconteceu com o webhook.
ALTER TABLE triggers ADD COLUMN name text NOT NULL DEFAULT '';
ALTER TABLE triggers ADD COLUMN last_event text NOT NULL DEFAULT '';
ALTER TABLE triggers ADD COLUMN last_event_at timestamptz;

-- A chave evita repetir a tarefa quando a ferramenta reenvia o mesmo evento.
ALTER TABLE tasks ADD COLUMN event_key text NOT NULL DEFAULT '';
ALTER TABLE tasks DROP CONSTRAINT tasks_trigger_issue_key;
CREATE UNIQUE INDEX tasks_trigger_issue_key ON tasks (trigger_id, issue_iid) WHERE issue_iid > 0;
CREATE INDEX tasks_trigger_created_idx ON tasks (trigger_id, created_at);

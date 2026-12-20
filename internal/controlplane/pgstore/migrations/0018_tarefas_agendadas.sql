-- Tarefas agendadas são gatilhos acionados pelo relógio. Sem próxima execução,
-- o agendamento está pausado.
ALTER TABLE triggers ADD COLUMN cron text NOT NULL DEFAULT '';
ALTER TABLE triggers ADD COLUMN time_zone text NOT NULL DEFAULT '';
ALTER TABLE triggers ADD COLUMN next_run_at timestamptz;
CREATE INDEX triggers_next_run_idx ON triggers (next_run_at) WHERE next_run_at IS NOT NULL;

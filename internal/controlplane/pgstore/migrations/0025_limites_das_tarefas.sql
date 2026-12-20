-- Limites por tarefa que antes ficavam na memória do processo: um reinício os
-- zerava.

-- Instruções (comentários) entregues ao agente, para o limite por hora.
CREATE TABLE task_notes (
    task_id  text NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
    at       timestamptz NOT NULL
);
CREATE INDEX task_notes_task_idx ON task_notes (task_id, at);

-- O que o agente já fez na issue desde a última instrução.
ALTER TABLE tasks ADD COLUMN issue_actions integer NOT NULL DEFAULT 0;

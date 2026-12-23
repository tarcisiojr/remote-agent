-- A correção do CI de cada gatilho de repositório; nula, desligada.
ALTER TABLE triggers ADD COLUMN fix jsonb;

-- Uma linha por MR que a plataforma abriu numa tarefa com a correção ligada. O número de
-- tentativas fica aqui: um reinício não o zera.
CREATE TABLE change_fixes (
    id         text PRIMARY KEY,
    task_id    text NOT NULL REFERENCES tasks (id) ON DELETE CASCADE,
    iid        integer NOT NULL,
    branch     text NOT NULL,
    state      text NOT NULL CHECK (state IN ('watching', 'sending', 'working', 'stopped', 'done')),
    attempts   integer NOT NULL,
    check_at   timestamptz,
    version    integer NOT NULL,
    data       jsonb NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (task_id, iid)
);
CREATE INDEX change_fixes_due ON change_fixes (check_at) WHERE check_at IS NOT NULL;

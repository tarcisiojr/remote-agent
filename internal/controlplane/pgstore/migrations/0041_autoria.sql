-- Autoria do que sai de cada sessão: qual agente, com a pessoa ou sozinho e,
-- sozinho, por causa de quê e com a autorização de quem. É gravada ao abrir a
-- sessão e não muda depois. Uma sessão sem registro é anterior a esta versão.

CREATE TABLE session_marks (
    sandbox_id    text NOT NULL REFERENCES sandboxes (id) ON DELETE CASCADE,
    session       text NOT NULL,
    agent         text NOT NULL,
    mode          text NOT NULL CHECK (mode IN ('assisted', 'autonomous')),
    trigger_kind  text NOT NULL DEFAULT '',
    task_id       text NOT NULL DEFAULT '',
    authorized_by text NOT NULL DEFAULT '',
    created_at    timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (sandbox_id, session)
);

-- A tarefa que abriu a sandbox; vazio, foi a pessoa. Fica na sandbox, e sem
-- referência, porque a tarefa some junto com o gatilho.
ALTER TABLE sandboxes ADD COLUMN origin_task text NOT NULL DEFAULT '';
UPDATE sandboxes s SET origin_task = t.id FROM (
    SELECT DISTINCT ON (sandbox_id) sandbox_id, id FROM tasks WHERE sandbox_id <> '' ORDER BY sandbox_id, created_at DESC, id DESC
) t WHERE t.sandbox_id = s.id;

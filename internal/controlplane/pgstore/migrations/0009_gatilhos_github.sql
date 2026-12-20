-- Gatilhos do GitHub. A tarefa passa a ser única por gatilho: "grupo/projeto"
-- pode existir nos dois servidores.
ALTER TABLE triggers ADD COLUMN provider text NOT NULL DEFAULT 'gitlab';

ALTER TABLE tasks DROP CONSTRAINT tasks_project_issue_iid_key;
ALTER TABLE tasks ADD CONSTRAINT tasks_trigger_issue_key UNIQUE (trigger_id, issue_iid);
DROP INDEX tasks_branch_idx;
CREATE INDEX tasks_branch_idx ON tasks (trigger_id, branch);

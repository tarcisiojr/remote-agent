-- Listas paginadas por data, com o ID no desempate.
CREATE INDEX audit_log_page_idx ON audit_log (at, id);
DROP INDEX audit_log_at_idx;
CREATE INDEX tasks_page_idx ON tasks (created_at, id);

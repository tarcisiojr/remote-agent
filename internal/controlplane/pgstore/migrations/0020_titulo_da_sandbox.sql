-- Título legível da sandbox. title_by_user impede o agente de trocar o que a
-- pessoa escolheu.
ALTER TABLE sandboxes ADD COLUMN title text NOT NULL DEFAULT '';
ALTER TABLE sandboxes ADD COLUMN title_by_user boolean NOT NULL DEFAULT false;
UPDATE sandboxes s SET title = left(regexp_replace(t.title, '\s+', ' ', 'g'), 80)
FROM (SELECT DISTINCT ON (sandbox_id) sandbox_id, title FROM tasks ORDER BY sandbox_id, created_at) t
WHERE t.sandbox_id = s.id;

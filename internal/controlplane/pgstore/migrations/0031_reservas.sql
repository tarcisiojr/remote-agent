-- Sandboxes de reserva: um gatilho mantém algumas já clonadas e preparadas
-- (e desligadas) para as tarefas começarem sem esperar. pool é o gatilho dono
-- da reserva; vazio, a sandbox é de uso normal.
ALTER TABLE sandboxes ADD COLUMN pool text NOT NULL DEFAULT '';
CREATE INDEX sandboxes_pool ON sandboxes (pool, created_at) WHERE pool <> '';
ALTER TABLE triggers ADD COLUMN warm integer NOT NULL DEFAULT 0 CHECK (warm BETWEEN 0 AND 2);

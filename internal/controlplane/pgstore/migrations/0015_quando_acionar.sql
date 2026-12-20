-- O que aciona o agente: comentários com uma marca, a label e todos os
-- comentários da tarefa, ou todas as issues e comentários.
ALTER TABLE triggers ADD COLUMN listen text NOT NULL DEFAULT 'task' CHECK (listen IN ('mention', 'task', 'all'));
ALTER TABLE triggers ADD COLUMN mention text NOT NULL DEFAULT '';

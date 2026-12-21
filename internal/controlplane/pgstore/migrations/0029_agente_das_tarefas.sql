-- Agente que executa as tarefas de um gatilho ou agendamento; vazio, o padrão
-- da sandbox (o do blueprint ou o da plataforma).
ALTER TABLE triggers ADD COLUMN agent text NOT NULL DEFAULT '';

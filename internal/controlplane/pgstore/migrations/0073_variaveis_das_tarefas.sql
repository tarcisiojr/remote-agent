-- As variáveis da pessoa que as tarefas de um gatilho ou agendamento recebem. Um novo nasce
-- com nenhuma; os que já existem continuam com todas, marcados até o dono os rever. Num banco
-- restaurado de antes daqui, a restauração já criou as colunas, fechadas (ajustes.py), e o
-- que ela gravou fica.
ALTER TABLE triggers ADD COLUMN IF NOT EXISTS own_variables jsonb NOT NULL DEFAULT '{"mode": "all", "unreviewed": true}';
ALTER TABLE triggers ALTER COLUMN own_variables SET DEFAULT '{"mode": "none"}';

-- O mesmo na sandbox. Nula, foi a pessoa que a abriu, e ela recebe todas; as das tarefas e as
-- reservas que já existem continuam assim. freed_variables são as que o dono liberou só nela.
ALTER TABLE sandboxes ADD COLUMN IF NOT EXISTS own_variables jsonb;
ALTER TABLE sandboxes ADD COLUMN freed_variables text[] NOT NULL DEFAULT '{}';
UPDATE sandboxes SET own_variables = '{"mode": "all"}'
    WHERE own_variables IS NULL AND (origin_task <> '' OR pool IN (SELECT id FROM triggers) OR id IN (SELECT sandbox_id FROM tasks));

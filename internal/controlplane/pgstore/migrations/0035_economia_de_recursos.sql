-- Economia de recursos: exclusão das suspensas com aviso, limite de ligadas,
-- tamanhos e tarefas que esperam a vez. Aditiva: sem o administrador mexer,
-- nada é apagado, limitado ou redimensionado.

ALTER TABLE sandboxes
    ADD COLUMN size          text NOT NULL DEFAULT '',  -- vazio: o do blueprint
    ADD COLUMN pinned        boolean NOT NULL DEFAULT false,
    ADD COLUMN keep_on_until timestamptz,
    ADD COLUMN keep_on_since timestamptz,
    ADD COLUMN suspended_at  timestamptz,
    ADD COLUMN work          text NOT NULL DEFAULT '',  -- vazio: nunca se perguntou
    ADD COLUMN agreed_keep   bigint NOT NULL DEFAULT 0, -- prazo das concluídas ao suspender; 0 exige aviso
    ADD COLUMN delete_at     timestamptz,               -- a data prometida no aviso
    ADD COLUMN notice_at     timestamptz,
    ADD COLUMN notice_sent   boolean NOT NULL DEFAULT false;
UPDATE sandboxes SET suspended_at = updated_at WHERE state = 'suspended';

ALTER TABLE blueprints ADD COLUMN size text NOT NULL DEFAULT '';

-- O que falta dizer ao agente, enquanto a tarefa espera uma vaga.
ALTER TABLE tasks ADD COLUMN pending text NOT NULL DEFAULT '', ADD COLUMN waiting_since timestamptz;
CREATE INDEX tasks_espera ON tasks (waiting_since) WHERE state = 'waiting';

-- Quem já ajustou os limites recebe os novos com o padrão da plataforma, e não
-- com zero, que proíbe.
UPDATE platform_limits SET limits = '{"keepOnMax": 28800, "pinnedPerUser": 3}'::jsonb || limits;

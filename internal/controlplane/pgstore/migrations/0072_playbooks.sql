-- Playbooks: pedidos prontos, guardados como mais um tipo de item dos perfis.
ALTER TABLE profile_items DROP CONSTRAINT profile_items_kind_check;
ALTER TABLE profile_items ADD CONSTRAINT profile_items_kind_check CHECK (kind IN ('instructions', 'skill', 'playbook'));
-- Só o total: quem usou não fica em lugar nenhum.
ALTER TABLE profile_items ADD COLUMN uses bigint NOT NULL DEFAULT 0;

-- As regras já gravadas não têm os campos novos, e a falta seria lida como "não".
UPDATE organization SET profile_policy = profile_policy || '{"personalPlaybooks": true, "maxPlaybooks": 50}' WHERE profile_policy IS NOT NULL;
UPDATE teams SET profile_policy = profile_policy || '{"personalPlaybooks": true}' WHERE profile_policy IS NOT NULL;

-- O playbook de um gatilho, com a versão, os valores e uma cópia do conteúdo.
ALTER TABLE triggers ADD COLUMN playbook jsonb;
CREATE INDEX triggers_playbook ON triggers ((playbook ->> 'id')) WHERE playbook IS NOT NULL;

-- O pedido com que a primeira sessão da sandbox começa. Some ao ser usado.
CREATE TABLE sandbox_prompts (
    sandbox_id text PRIMARY KEY REFERENCES sandboxes (id) ON DELETE CASCADE,
    text       text NOT NULL,
    agent      text NOT NULL DEFAULT '' -- o que o playbook sugeriu
);

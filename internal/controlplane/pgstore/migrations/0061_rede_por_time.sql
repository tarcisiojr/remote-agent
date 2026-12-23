-- Destinos liberados a um time, com os mesmos pedidos e prazos dos de um blueprint: cada
-- pedido e cada liberação é de um blueprint ou de um time. Aditiva: o que existe continua
-- do blueprint.
ALTER TABLE network_grants DROP CONSTRAINT network_grants_pkey;
ALTER TABLE network_grants
    ALTER COLUMN blueprint_id DROP NOT NULL,
    ADD COLUMN team_id text REFERENCES teams (id) ON DELETE CASCADE,
    ADD CONSTRAINT network_grants_alvo CHECK (num_nonnulls(blueprint_id, team_id) = 1);
CREATE UNIQUE INDEX network_grants_destino ON network_grants (blueprint_id, team_id, host) NULLS NOT DISTINCT;
CREATE INDEX network_grants_time_idx ON network_grants (team_id) WHERE team_id IS NOT NULL;

-- Só quem é do time pede por ele: a saída leva junto os pedidos da pessoa. internal diz que
-- o nome leva à rede interna, pelo que o proxy recusou.
ALTER TABLE network_requests
    ALTER COLUMN blueprint_id DROP NOT NULL,
    ADD COLUMN team_id text,
    ADD COLUMN internal boolean NOT NULL DEFAULT false,
    ADD CONSTRAINT network_requests_alvo CHECK (num_nonnulls(blueprint_id, team_id) = 1),
    ADD CONSTRAINT network_requests_time FOREIGN KEY (team_id, requested_by) REFERENCES team_members (team_id, user_id) ON DELETE CASCADE;
DROP INDEX network_requests_pending_idx;
CREATE UNIQUE INDEX network_requests_pending_idx
    ON network_requests (blueprint_id, team_id, host) NULLS NOT DISTINCT WHERE status = 'pending';
CREATE INDEX network_requests_time_idx ON network_requests (team_id, requested_by) WHERE team_id IS NOT NULL;

-- Os nomes do limite que quem administra liberou por inteiro: só eles levam à rede interna. Um
-- limite gravado antes não diz quais são, e fica sem nenhum.
ALTER TABLE sandboxes ADD COLUMN network_limit_exact text[];

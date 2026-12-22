-- A credencial com que o agentd de cada sandbox renova o token dele. Só os
-- hashes ficam aqui.
CREATE TABLE agent_credentials (
    sandbox_id      text PRIMARY KEY REFERENCES sandboxes (id) ON DELETE CASCADE,
    current_hash    text NOT NULL DEFAULT '',
    pending_hash    text NOT NULL DEFAULT '',
    generation      bigint NOT NULL DEFAULT 0, -- da última emitida
    start_generation bigint NOT NULL DEFAULT 0, -- da primeira do container de agora
    held_hashes     text[] NOT NULL DEFAULT '{}', -- à espera, de criações que podem ter falhado
    revoked         boolean NOT NULL DEFAULT false,
    renewed_at      timestamptz,
    boot_expires_at timestamptz NOT NULL,     -- até quando vale o token do ambiente do container
    boot_key        text NOT NULL DEFAULT '', -- id da chave que o assinou; vazio até a plataforma subir
    boot_since      timestamptz                -- recusa os emitidos antes; nulo aceita todos
);

-- As que já existem têm no ambiente um token de 30 dias, contados de quando o
-- container foi criado ou recriado. Continuam com ele: depois disso, retomar
-- troca o container.
INSERT INTO agent_credentials (sandbox_id, boot_expires_at)
SELECT s.id, greatest(s.created_at, (SELECT max(a.at) FROM audit_log a WHERE a.action = 'sandbox.recover' AND a.target = s.id)) + interval '30 days'
FROM sandboxes s;

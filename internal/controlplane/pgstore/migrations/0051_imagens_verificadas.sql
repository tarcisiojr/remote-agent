-- O digest e a assinatura da imagem de cada versão, de cada blueprint salvo e
-- de cada agente. As que já existiam são assinadas uma única vez, na primeira partida: só elas têm a
-- marca, e o cofre guarda que isso já aconteceu.
ALTER TABLE blueprint_versions
    ADD COLUMN digest    text NOT NULL DEFAULT '',
    ADD COLUMN signature jsonb,
    ADD COLUMN adoptable boolean NOT NULL DEFAULT false;
ALTER TABLE blueprints
    ADD COLUMN digest    text NOT NULL DEFAULT '',
    ADD COLUMN signature jsonb,
    ADD COLUMN adoptable boolean NOT NULL DEFAULT false;
UPDATE blueprint_versions SET adoptable = true WHERE status = 'ready' AND image <> '';
UPDATE blueprints SET adoptable = true WHERE image <> '';
ALTER TABLE custom_agents
    ADD COLUMN digest    text NOT NULL DEFAULT '',
    ADD COLUMN signature jsonb,
    ADD COLUMN adoptable boolean NOT NULL DEFAULT false;
UPDATE custom_agents SET adoptable = true WHERE coalesce(agent->>'image', '') <> '';

-- A imagem com que a sandbox foi pedida: uma reserva de versão antiga não serve.
ALTER TABLE sandboxes ADD COLUMN image_digest text NOT NULL DEFAULT '';

-- O resultado da verificação é do conteúdo, e não da versão: cópias e versões que
-- usam a mesma imagem o dividem. As falhas ficam à parte, porque são muitas e quase
-- toda consulta só quer a situação. requested_at marca as pedidas de novo.
CREATE TABLE image_scans (
    digest       text PRIMARY KEY,
    base         text NOT NULL DEFAULT '',
    requested_at timestamptz,
    scan         jsonb NOT NULL,
    findings     jsonb NOT NULL DEFAULT '[]'
);

CREATE TABLE image_exceptions (
    id         text PRIMARY KEY,
    scope      text NOT NULL,
    target_id  text NOT NULL DEFAULT '',
    kind       text NOT NULL,
    vuln_id    text NOT NULL DEFAULT '',
    package    text NOT NULL DEFAULT '',
    reason     text NOT NULL,
    author     text NOT NULL,
    author_id  text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL DEFAULT now(),
    expires_at timestamptz NOT NULL,
    revoked_by text NOT NULL DEFAULT '',
    revoked_at timestamptz,
    noticed    boolean NOT NULL DEFAULT false,
    closed     boolean NOT NULL DEFAULT false
);

-- Impedir versões com falhas críticas é o padrão das instalações novas. Quem já usa
-- só é avisado, até a organização mudar (a mesma técnica da 0047).
UPDATE organization SET policy = policy || '{"blueprints": {"blockFrom": "never"}}'
WHERE EXISTS (SELECT 1 FROM users);

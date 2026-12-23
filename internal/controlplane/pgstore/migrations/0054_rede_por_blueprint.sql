-- Uma lista refeita não repete a revisão da anterior: quem ainda edita a antiga é recusado.
CREATE SEQUENCE network_list_revisions;

-- Destinos que uma lista mantém. Sem linha, vale a da organização: não ter lista e
-- ter uma vazia são coisas diferentes. Sem chave para o blueprint, porque os do
-- catálogo não têm linha no banco. Quantos cabem é conferido ao editar: a lista copiada
-- do limite de uma sandbox pode ter mais.
CREATE TABLE network_lists (
    scope       text NOT NULL CHECK (scope IN ('blueprint', 'team')),
    target_id   text NOT NULL,
    hosts       text[] NOT NULL,
    revision    bigint NOT NULL DEFAULT nextval('network_list_revisions'),
    updated_by  text NOT NULL DEFAULT '',
    updated_at  timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (scope, target_id)
);

-- Destinos fora da organização, liberados a um blueprint. Sem expires_at, sem prazo.
CREATE TABLE network_grants (
    blueprint_id text NOT NULL,
    host         text NOT NULL,
    reason       text NOT NULL,
    requested_by uuid REFERENCES users(id) ON DELETE SET NULL,
    created_by   text NOT NULL DEFAULT '',
    created_at   timestamptz NOT NULL DEFAULT now(),
    expires_at   timestamptz,
    noticed      boolean NOT NULL DEFAULT false,
    PRIMARY KEY (blueprint_id, host)
);

CREATE TABLE network_requests (
    id           text PRIMARY KEY,
    blueprint_id text NOT NULL,
    host         text NOT NULL,
    reason       text NOT NULL,
    requested_by uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    status       text NOT NULL CHECK (status IN ('pending', 'approved', 'rejected', 'expired')),
    decided_by   text NOT NULL DEFAULT '',
    decided_at   timestamptz,
    note         text NOT NULL DEFAULT '',
    created_at   timestamptz NOT NULL DEFAULT now(),
    expires_at   timestamptz NOT NULL
);
CREATE UNIQUE INDEX network_requests_pending_idx
    ON network_requests (blueprint_id, host) WHERE status = 'pending';

-- O que foi recusado a cada sandbox. Só o dono dela vê, e some com ela.
CREATE TABLE sandbox_network_blocks (
    sandbox_id text NOT NULL REFERENCES sandboxes(id) ON DELETE CASCADE,
    host       text NOT NULL,
    cause      text NOT NULL,
    count      integer NOT NULL,
    last_at    timestamptz NOT NULL,
    PRIMARY KEY (sandbox_id, host)
);

-- O que a sandbox não pode ultrapassar, mesmo trocando de blueprint. NULL é sem
-- limite, e '{}' é nada além do agente.
ALTER TABLE sandboxes ADD COLUMN network_limit text[];

-- Se o proxy reconhece de que sandbox é o tráfego.
CREATE TABLE network_identity (
    only_row   boolean PRIMARY KEY DEFAULT true CHECK (only_row),
    state      text NOT NULL,
    checked_at timestamptz NOT NULL
);

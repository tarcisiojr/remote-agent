-- O navegador da sandbox: quais blueprints o ligam e os prints que o agente tira.
ALTER TABLE blueprints ADD COLUMN browser boolean NOT NULL DEFAULT false;
-- Se o ambiente da sandbox tem o navegador: o blueprint pode mudar depois. Nenhuma das que
-- já existem tem.
ALTER TABLE sandboxes ADD COLUMN browser boolean NOT NULL DEFAULT false;

-- Dado do dono da sandbox, que some com ela. O prazo é uma regra (limits.printKeep), e
-- não uma coluna: encurtá-lo vale também para os que já existem.
CREATE TABLE sandbox_prints (
    id         text PRIMARY KEY,
    sandbox_id text NOT NULL REFERENCES sandboxes (id) ON DELETE CASCADE,
    session    text NOT NULL DEFAULT '',
    url        text NOT NULL DEFAULT '',
    title      text NOT NULL DEFAULT '',
    media_type text NOT NULL CHECK (media_type IN ('image/png', 'image/jpeg')),
    width      integer NOT NULL,
    height     integer NOT NULL,
    created_at timestamptz NOT NULL,
    image      bytea NOT NULL CHECK (octet_length(image) <= 524288)
);
CREATE INDEX sandbox_prints_recent ON sandbox_prints (sandbox_id, created_at DESC);
-- PNG e JPEG já vêm comprimidos.
ALTER TABLE sandbox_prints ALTER COLUMN image SET STORAGE EXTERNAL;

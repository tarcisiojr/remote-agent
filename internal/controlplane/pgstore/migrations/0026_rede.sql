-- Destinos da internet que o administrador libera ou desliga em
-- Configurações > Rede, somados aos da instalação.
CREATE TABLE network_rules (
    host        text PRIMARY KEY,
    allowed     boolean NOT NULL,
    created_by  text NOT NULL DEFAULT '',
    created_at  timestamptz NOT NULL DEFAULT now()
);

-- Domínios recusados pelo proxy de saída, para o administrador decidir.
CREATE TABLE network_blocks (
    host     text PRIMARY KEY,
    count    integer NOT NULL,
    last_at  timestamptz NOT NULL
);
CREATE INDEX network_blocks_last_idx ON network_blocks (last_at DESC);

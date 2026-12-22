-- Quantas renovações seguidas usaram a mesma credencial, e quando foi a última que
-- contou: a sandbox que não consegue gravar a nova esconde uma cópia.
ALTER TABLE agent_credentials
    ADD COLUMN repeats     integer NOT NULL DEFAULT 0,
    ADD COLUMN repeated_at timestamptz;

-- Os segredos sorteados, de antes de eles saírem da chave da plataforma, são os
-- únicos que o hash ainda confere. A plataforma os marca na primeira partida.
ALTER TABLE triggers ADD COLUMN secret_drawn boolean NOT NULL DEFAULT false;

-- A impressão da AGENT_KEY da última partida, para perceber que ela mudou. A chave
-- nunca fica aqui.
CREATE TABLE platform_key (
    only_row    boolean PRIMARY KEY DEFAULT true CHECK (only_row),
    fingerprint text NOT NULL,
    updated_at  timestamptz NOT NULL DEFAULT now()
);

-- As tarefas divididas entre agentes (ADR 0066).

-- As partes ficam em data: elas mudam junto com o estado, e version impede que duas mudanças
-- se percam. team_id não tem chave estrangeira: se o time acabar, as partes que faltam não
-- nascem, em vez de virarem pessoais.
CREATE TABLE splits (
    id         text PRIMARY KEY,
    owner_id   uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    team_id    text NOT NULL DEFAULT '',
    state      text NOT NULL CHECK (state IN ('proposed', 'running', 'joining', 'done', 'canceled')),
    -- open é Split.Open: a plataforma ainda tem o que fazer nela.
    open       boolean NOT NULL,
    -- held é a que voltou de um backup: nada anda até a pessoa confirmar.
    held       boolean NOT NULL DEFAULT false,
    version    integer NOT NULL,
    data       jsonb NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX splits_owner ON splits (owner_id, created_at DESC);
CREATE INDEX splits_open ON splits (updated_at) WHERE open;

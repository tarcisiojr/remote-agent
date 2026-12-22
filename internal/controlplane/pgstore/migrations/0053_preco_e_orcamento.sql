-- Preço do recurso reservado e verba mensal dos times. Aditiva: sem linhas nas
-- duas tabelas, nada muda.

-- Uma linha só. Sem ela, não há custo em lugar nenhum.
CREATE TABLE usage_price (
    one       boolean PRIMARY KEY DEFAULT true CHECK (one),
    currency  text   NOT NULL CHECK (currency <> '' AND char_length(currency) <= 12),
    -- Em milionésimos da moeda.
    cpu_hour  bigint NOT NULL CHECK (cpu_hour BETWEEN 0 AND 1000000000000000),
    gb_hour   bigint NOT NULL CHECK (gb_hour BETWEEN 0 AND 1000000000000000),
    time_zone text   NOT NULL,
    CHECK (cpu_hour > 0 OR gb_hour > 0)
);

-- A verba do mês de um time, em milionésimos da moeda. Sem linha, o time não tem
-- orçamento. O gasto não é guardado: é sempre somado de usage_runs.
CREATE TABLE team_budgets (
    team_id       text PRIMARY KEY REFERENCES teams (id) ON DELETE CASCADE,
    amount        bigint NOT NULL CHECK (amount BETWEEN 1 AND 1000000000000000),
    -- O maior nível já avisado, e em que mês.
    noticed_month date,
    noticed_level smallint NOT NULL DEFAULT 0
);

-- Para somar o custo de uma sandbox.
CREATE INDEX usage_runs_sandbox ON usage_runs (sandbox_id);

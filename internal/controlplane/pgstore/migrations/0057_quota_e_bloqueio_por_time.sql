-- Quantas sandboxes um time pode ter ligadas, e impedir novas ao atingir a verba do
-- mês. Aditiva: sem mudar nada, nenhum time tem quota e nenhum impede.
ALTER TABLE team_budgets
    -- Um time pode ter quota sem ter verba.
    ALTER COLUMN amount DROP NOT NULL,
    ADD COLUMN block   boolean NOT NULL DEFAULT false,
    ADD COLUMN running integer CHECK (running BETWEEN 1 AND 10000),
    ADD CONSTRAINT team_budgets_something CHECK (amount IS NOT NULL OR running IS NOT NULL),
    ADD CONSTRAINT team_budgets_block CHECK (NOT block OR amount IS NOT NULL);

-- O mês da verba cuja falta já foi contada ao dono da tarefa e na issue dela.
ALTER TABLE tasks ADD COLUMN budget_told date;

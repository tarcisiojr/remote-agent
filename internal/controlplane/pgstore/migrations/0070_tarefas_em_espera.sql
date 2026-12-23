-- Tarefas em espera: o prazo de cada gatilho, a vez dele na fila e o que se confere
-- depois de esperar. Aditiva: uma tarefa que já esperava continua na fila, e o que não se
-- sabe dela (como foi pedida, o texto que tinha) não é conferido.
ALTER TABLE triggers
    -- Por quantos dias uma tarefa dele espera; 35 cobre um mês inteiro sem verba no time.
    ADD COLUMN wait_days integer NOT NULL DEFAULT 35 CHECK (wait_days BETWEEN 1 AND 90),
    -- Quando a última tarefa dele saiu da fila para começar; nulo, nenhuma saiu.
    ADD COLUMN turn_at timestamptz;

ALTER TABLE tasks
    -- O código do que ela espera; o texto continua em detail.
    ADD COLUMN wait_reason text NOT NULL DEFAULT '',
    -- O último pedido de uma pessoa, e como ele foi feito.
    ADD COLUMN asked_at    timestamptz,
    ADD COLUMN asked_how   text NOT NULL DEFAULT '',
    -- O resumo do título e do texto da issue nesse pedido.
    ADD COLUMN issue_sum   text NOT NULL DEFAULT '',
    -- Voltou de um backup: só começa quando uma pessoa confirmar.
    ADD COLUMN restored    boolean NOT NULL DEFAULT false;
UPDATE tasks SET asked_at = waiting_since,
    -- O motivo só estava no texto.
    wait_reason = CASE WHEN detail LIKE 'esperando uma vaga no time:%' THEN 'team_limit'
                       WHEN detail LIKE 'esperando o orçamento do time:%' THEN 'team_budget'
                       ELSE 'limit' END
    WHERE state = 'waiting';

-- A lista da fila as lê a cada poucos segundos.
CREATE INDEX change_fixes_held ON change_fixes (created_at) WHERE state = 'watching' AND data ->> 'waits' <> '';

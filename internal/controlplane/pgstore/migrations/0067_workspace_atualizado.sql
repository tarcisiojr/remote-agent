-- A atualização do workspace salvo num blueprint. Aditiva: nada muda para quem não a liga.

-- O workspace que a versão pôs para valer, na mesma linha da imagem dela: quem lê a versão
-- leva os dois juntos. Vazio, vale o do blueprint, que também passa a ser o novo.
ALTER TABLE blueprint_versions ADD COLUMN workspace text NOT NULL DEFAULT '';

-- A atualização automática também busca o código e salva o workspace de novo.
ALTER TABLE blueprint_upkeep ADD COLUMN workspace boolean NOT NULL DEFAULT false;

-- Volumes a apagar: a cópia que ainda não vale, anotada antes de começar, e o workspace que
-- foi trocado. Saem uma hora depois, também se a plataforma cair no meio.
CREATE TABLE workspace_leftovers (
    volume text PRIMARY KEY,
    since  timestamptz NOT NULL
);

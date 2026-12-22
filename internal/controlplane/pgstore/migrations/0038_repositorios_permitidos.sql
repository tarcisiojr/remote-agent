-- Em quais repositórios a organização, os times e as contas de código deixam os
-- agentes trabalharem. Aditiva: o que já existe fica em "todos", e ninguém
-- alcança mais nem menos do que alcançava.
ALTER TABLE organization ADD COLUMN repositories jsonb NOT NULL DEFAULT '{"all": true, "only": []}';
ALTER TABLE teams ADD COLUMN repositories jsonb NOT NULL DEFAULT '{"all": true, "only": []}';
ALTER TABLE git_connections ADD COLUMN repositories jsonb NOT NULL DEFAULT '{"all": true, "only": []}';
-- Um time novo só segue a organização, mas a conta nova diz a escolha da pessoa:
-- sem ela, a gravação falha em vez de liberar tudo.
ALTER TABLE git_connections ALTER COLUMN repositories DROP DEFAULT;

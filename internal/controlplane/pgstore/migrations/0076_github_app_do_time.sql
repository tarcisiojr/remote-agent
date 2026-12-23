-- Contas de time por um GitHub App instalado. Aditiva: as que existem não mudam.
-- has_key diz que o cofre tem a chave privada do App; ela não sai de lá.
ALTER TABLE code_apps ADD COLUMN has_key boolean NOT NULL DEFAULT false;

-- installation_id é a instalação do App no servidor; 0 nas outras formas de credencial. Só
-- um time tem uma conta assim: o robô não é de uma pessoa.
-- repo_ids são os números dos repositórios que alguém provou administrar: um nome pode
-- passar a ser de outro repositório.
ALTER TABLE git_connections
    ADD COLUMN installation_id bigint NOT NULL DEFAULT 0,
    ADD COLUMN repo_ids jsonb NOT NULL DEFAULT '{}',
    DROP CONSTRAINT git_connections_credencial,
    ADD CONSTRAINT git_connections_credencial CHECK (
        auth = 'token' AND app_id = '' AND reconnect = '' AND installation_id = 0
        OR auth = 'oauth' AND app_id <> '' AND installation_id = 0
        OR auth = 'installation' AND app_id <> '' AND installation_id > 0 AND team_id IS NOT NULL);

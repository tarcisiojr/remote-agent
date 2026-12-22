-- Contas de código do time: a mesma tabela das pessoais, com o time no lugar do
-- dono. Aditiva: as contas que existem continuam da pessoa, e nenhum recurso
-- muda de conta. Os índices por pessoa seguem valendo, porque nulo não colide.
ALTER TABLE git_connections ALTER COLUMN owner_id DROP NOT NULL;
ALTER TABLE git_connections
    ADD COLUMN team_id    text REFERENCES teams (id) ON DELETE CASCADE,
    -- Quem cadastrou, para mostrar a quem administra. A conta é do time e fica
    -- quando a pessoa sai.
    ADD COLUMN created_by uuid REFERENCES users (id) ON DELETE SET NULL,
    ADD CONSTRAINT git_connections_titular CHECK ((owner_id IS NULL) <> (team_id IS NULL));
CREATE UNIQUE INDEX git_connections_time_nome ON git_connections (team_id, lower(name)) WHERE team_id IS NOT NULL;
CREATE UNIQUE INDEX git_connections_time_padrao ON git_connections (team_id, base_url) WHERE is_default AND team_id IS NOT NULL;

-- A conta de time com que a cópia do repositório foi lida; vazio, foi a da
-- pessoa. Uma não serve à outra: quem sai do time perde o que só ele alcançava.
ALTER TABLE repo_bases ADD COLUMN team_connection_id text NOT NULL DEFAULT '';

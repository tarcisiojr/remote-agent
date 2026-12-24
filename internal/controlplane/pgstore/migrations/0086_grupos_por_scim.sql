-- Os grupos que o provedor de login manda por SCIM (ADR 0063).

-- De onde vêm os grupos que valem: do token do login ou do SCIM. Nunca dos dois.
ALTER TABLE login_groups ADD COLUMN source text NOT NULL DEFAULT 'login' CHECK (source IN ('login', 'scim'));
-- O grupo recebido a que cada nome foi ligado. Vazio, ninguém o escolheu; o de um grupo apagado
-- fica, porque outro de mesmo nome não é ele. Por isso não há chave estrangeira.
ALTER TABLE login_groups ADD COLUMN admin_directory_group text NOT NULL DEFAULT '';
ALTER TABLE login_group_links ADD COLUMN directory_group text NOT NULL DEFAULT '';

-- A referência é a login_groups, e não a directories: gravar um grupo grande não pode segurar
-- a linha que todo login trava.
CREATE TABLE directory_groups (
    id          text PRIMARY KEY,
    provider    text NOT NULL REFERENCES login_groups (provider) ON DELETE CASCADE,
    external_id text NOT NULL DEFAULT '',
    name        text NOT NULL,
    created_at  timestamptz NOT NULL,
    updated_at  timestamptz NOT NULL
);
CREATE UNIQUE INDEX directory_groups_name ON directory_groups (provider, lower(name));
CREATE UNIQUE INDEX directory_groups_external ON directory_groups (provider, external_id) WHERE external_id <> '';

-- member é o id de directory_users, como o provedor o mandou: pode não existir.
CREATE TABLE directory_members (
    group_id text NOT NULL REFERENCES directory_groups (id) ON DELETE CASCADE,
    member   text NOT NULL,
    PRIMARY KEY (group_id, member)
);
CREATE INDEX directory_members_member ON directory_members (member);

ALTER TABLE directories ADD COLUMN max_leaves integer NOT NULL DEFAULT 10; -- pessoas que perdem um time por hora; 0 não limita
ALTER TABLE directory_users ADD COLUMN left_at timestamptz; -- a última vez que um aviso lhe tirou um time; voltar não apaga
CREATE INDEX directory_users_left ON directory_users (provider, left_at);

-- O provedor cujo grupo, por SCIM, deu o papel de administrador. Só esse papel sai com o grupo.
ALTER TABLE users ADD COLUMN admin_group text NOT NULL DEFAULT '';

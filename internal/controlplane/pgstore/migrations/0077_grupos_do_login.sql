-- Os grupos que um provedor de login informa e o time que cada um dá (ADR 0053).
-- provider é "sso", o login da instalação, ou o id de login_providers: o da instalação
-- não tem linha lá, e por isso não há chave estrangeira.
CREATE TABLE login_groups (
    provider    text PRIMARY KEY,
    claim       text NOT NULL DEFAULT '', -- vazio, os grupos não valem
    admin_group text NOT NULL DEFAULT '', -- vazio, nenhum grupo dá o papel de administrador
    issuer      text NOT NULL DEFAULT '', -- o endereço do provedor quando as regras foram guardadas
    problem     text NOT NULL DEFAULT '',
    problem_at  timestamptz,
    notified_at timestamptz -- o último aviso a quem administra
);

CREATE TABLE login_group_links (
    provider   text NOT NULL REFERENCES login_groups (provider) ON DELETE CASCADE,
    group_name text NOT NULL,
    team_id    text NOT NULL REFERENCES teams (id) ON DELETE CASCADE,
    role       text NOT NULL CHECK (role IN ('maintainer', 'member')),
    PRIMARY KEY (provider, group_name, team_id)
);
CREATE INDEX login_group_links_time ON login_group_links (team_id);

-- Quem já está num time foi incluído à mão, e continua assim.
ALTER TABLE team_members ADD COLUMN from_group text NOT NULL DEFAULT '';
-- O último login da pessoa não trouxe os grupos: não se sabe se ela ainda está neles.
ALTER TABLE team_members ADD COLUMN group_unsure boolean NOT NULL DEFAULT false;

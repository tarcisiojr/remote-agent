-- Variáveis de um time e as de uma pessoa num repositório. O valor fica no cofre, em
-- variables/<id>; as da pessoa que valem em todos os repositórios continuam só lá. Aditiva.
CREATE TABLE variables (
    id         text PRIMARY KEY,
    owner_id   uuid REFERENCES users (id) ON DELETE CASCADE,
    team_id    text REFERENCES teams (id) ON DELETE CASCADE,
    -- "servidor/caminho", em minúsculas; vazio, vale em todos os repositórios.
    repo       text NOT NULL DEFAULT '',
    name       text NOT NULL,
    -- Se o cofre confirmou o valor: uma gravação ou exclusão que parou no meio deixa a linha sem ele.
    has_value  boolean NOT NULL DEFAULT false,
    saved_by   uuid REFERENCES users (id) ON DELETE SET NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT variables_titular CHECK (num_nonnulls(owner_id, team_id) = 1),
    CONSTRAINT variables_repositorio CHECK (team_id IS NOT NULL OR repo <> '')
);
CREATE UNIQUE INDEX variables_nome ON variables (owner_id, team_id, repo, name) NULLS NOT DISTINCT;
CREATE INDEX variables_time_idx ON variables (team_id) WHERE team_id IS NOT NULL;

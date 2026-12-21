-- Imagens de agentes trocadas ou apagadas que uma sandbox ainda usava. A
-- plataforma tenta removê-las de tempos em tempos, até nenhuma sandbox usar.
CREATE TABLE agent_leftovers (
    image      text PRIMARY KEY,
    created_at timestamptz NOT NULL DEFAULT now()
);

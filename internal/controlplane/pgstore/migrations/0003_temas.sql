-- Temas instaláveis: o manifesto é dado validado; o CSS é gerado na leitura.

CREATE TABLE themes (
    id            text PRIMARY KEY,
    name          text NOT NULL,
    title         text NOT NULL,
    version       text NOT NULL DEFAULT '',
    product_name  text NOT NULL DEFAULT '',
    manifest      jsonb NOT NULL,
    active        boolean NOT NULL DEFAULT false,
    created_by    text NOT NULL,
    created_at    timestamptz NOT NULL DEFAULT now()
);
-- No máximo um tema ativo; nenhum ativo significa o tema padrão.
CREATE UNIQUE INDEX themes_active_idx ON themes (active) WHERE active;

-- Processadores de cada sandbox do blueprint; 0 usa o padrão da plataforma.
ALTER TABLE blueprints ADD COLUMN cpus integer NOT NULL DEFAULT 0;

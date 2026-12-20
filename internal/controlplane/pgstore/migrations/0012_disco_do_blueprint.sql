-- Disco de cada sandbox do blueprint, em GB; 0 usa o padrão da plataforma.
ALTER TABLE blueprints ADD COLUMN disk_gb integer NOT NULL DEFAULT 0;

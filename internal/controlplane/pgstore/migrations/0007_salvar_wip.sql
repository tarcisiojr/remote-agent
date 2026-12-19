-- Envio do trabalho não commitado ao repositório ao parar: só com o aceite da pessoa.
ALTER TABLE sandboxes ADD COLUMN save_wip boolean NOT NULL DEFAULT false;

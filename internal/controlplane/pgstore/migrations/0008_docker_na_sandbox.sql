-- Blueprint cuja sandbox tem um Docker próprio, isolado na microVM dela.
ALTER TABLE blueprints ADD COLUMN docker boolean NOT NULL DEFAULT false;

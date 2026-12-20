-- O número sequencial contava quantas ações a plataforma já teve. Ele continua
-- só para ordenar por dentro; quem lê a auditoria recebe um ID sorteado.
ALTER TABLE audit_log ADD COLUMN public_id text NOT NULL DEFAULT 'aud-' || replace(gen_random_uuid()::text, '-', '');
CREATE UNIQUE INDEX audit_log_public_id_idx ON audit_log (public_id);

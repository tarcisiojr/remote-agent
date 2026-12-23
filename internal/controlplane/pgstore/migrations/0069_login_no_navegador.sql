-- A pessoa vê onde está conectada, e a organização limita o tempo sem uso (ADR 0045).
-- Todo login até aqui valia 12 horas; o uso começa a contar agora.
ALTER TABLE web_sessions
    ADD COLUMN id text,
    ADD COLUMN device text NOT NULL DEFAULT '',
    ADD COLUMN created_at timestamptz,
    ADD COLUMN last_seen_at timestamptz NOT NULL DEFAULT now();
UPDATE web_sessions SET id = 'lgn-' || replace(gen_random_uuid()::text, '-', ''), created_at = expires_at - interval '12 hours';
ALTER TABLE web_sessions ALTER COLUMN id SET NOT NULL, ALTER COLUMN created_at SET NOT NULL, ADD UNIQUE (id);
-- As consultas comparam o texto: o id que chega pode não ser um uuid.
CREATE INDEX web_sessions_user_idx ON web_sessions ((user_id::text));

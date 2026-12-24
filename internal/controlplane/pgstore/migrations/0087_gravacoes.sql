-- As gravações de sessões. Não dependem da sandbox, que pode ser apagada antes, e somem com
-- a conta da pessoa. O conteúdo está cifrado: cada gravação tem a própria chave, guardada
-- aqui cifrada com a que fica no cofre.
CREATE TABLE session_recordings (
    id                 text PRIMARY KEY,
    owner_id           uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    sandbox_id         text NOT NULL,
    sandbox_title      text NOT NULL DEFAULT '',
    session            text NOT NULL,
    teams              text[] NOT NULL DEFAULT '{}',
    session_created_at timestamptz NOT NULL,
    started_at         timestamptz NOT NULL,
    keep_until         timestamptz NOT NULL,
    ended_at           timestamptz,
    end_reason         text NOT NULL DEFAULT '',
    bytes              bigint NOT NULL DEFAULT 0,
    duration_ms        bigint NOT NULL DEFAULT 0,
    chunks             integer NOT NULL DEFAULT 0,
    key                bytea NOT NULL
);
-- Uma gravação por vez em cada sessão.
CREATE UNIQUE INDEX session_recordings_open ON session_recordings (sandbox_id, session) WHERE ended_at IS NULL;
CREATE INDEX session_recordings_owner ON session_recordings (owner_id, started_at DESC);

CREATE TABLE session_recording_chunks (
    recording_id text NOT NULL REFERENCES session_recordings (id) ON DELETE CASCADE,
    seq          integer NOT NULL,
    data         bytea NOT NULL CHECK (octet_length(data) <= 1048576),
    PRIMARY KEY (recording_id, seq)
);
-- O conteúdo já vem comprimido e cifrado.
ALTER TABLE session_recording_chunks ALTER COLUMN data SET STORAGE EXTERNAL;

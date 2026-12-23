-- Quem conduziu a sessão de outra pessoa. Aditiva: sem linhas aqui, só o dono digita.
-- A política fica no jsonb da organização e dos times, e ausente é desligado.
CREATE TABLE session_drives (
    id         text PRIMARY KEY,
    sandbox_id text NOT NULL REFERENCES sandboxes (id) ON DELETE CASCADE,
    session    text NOT NULL,
    -- Sem chave estrangeira: o convite some quando acaba, e o registro de quem
    -- conduziu fica enquanto a sandbox existir.
    share_id   text NOT NULL,
    user_id    uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    created_at timestamptz NOT NULL,
    expires_at timestamptz NOT NULL,
    -- A primeira tecla. Dela em diante, o que sai da sandbox diz que outra pessoa a conduziu.
    typed_at   timestamptz,
    ended_at   timestamptz,
    reason     text NOT NULL DEFAULT '',
    CHECK ((ended_at IS NULL) = (reason = ''))
);
-- Uma pessoa por vez na sandbox inteira: quem conduz alcança as outras sessões dela.
CREATE UNIQUE INDEX session_drives_uma_por_vez ON session_drives (sandbox_id) WHERE ended_at IS NULL;
CREATE INDEX session_drives_sandbox ON session_drives (sandbox_id, created_at);

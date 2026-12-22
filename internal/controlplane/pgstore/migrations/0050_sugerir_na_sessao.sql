-- Quem acompanha a sessão pode sugerir um texto, que só chega ao agente se o dono
-- aceitar. Aditiva: os convites que já existem seguem só para ver.
ALTER TABLE session_shares DROP CONSTRAINT session_shares_level_check;
ALTER TABLE session_shares ADD CONSTRAINT session_shares_level_check CHECK (level IN ('watch', 'suggest'));

-- O fim do convite leva as sugestões dele.
CREATE TABLE session_suggestions (
    id          text PRIMARY KEY,
    share_id    text NOT NULL REFERENCES session_shares (id) ON DELETE CASCADE,
    -- A sessão em que foi escrita: o convite refeito pode ser de outra, de mesmo nome.
    session_created_at timestamptz NOT NULL,
    -- A linha inteira, como o dono a vê e como o agente a recebe. Nada a altera.
    text        text NOT NULL,
    digest      text NOT NULL, -- SHA-256 de text
    state       text NOT NULL CHECK (state IN ('pending', 'accepted', 'refused', 'expired', 'withdrawn')),
    -- O que houve com a aceita: a caminho, entregue, na linha sem o Enter, não se
    -- sabe, ou levada pelo dono.
    delivery    text NOT NULL DEFAULT '' CHECK (delivery IN ('', 'sending', 'sent', 'unsent', 'unknown', 'copied')),
    created_at  timestamptz NOT NULL,
    expires_at  timestamptz NOT NULL,
    answered_at timestamptz,
    CHECK ((state = 'accepted') = (delivery <> ''))
);
CREATE INDEX session_suggestions_convite ON session_suggestions (share_id, created_at);
-- A mesma sugestão não espera duas vezes, nem enquanto a primeira é entregue.
CREATE UNIQUE INDEX session_suggestions_repetida ON session_suggestions (share_id, digest) WHERE state = 'pending' OR delivery = 'sending';

-- A conversa com a sessão por um serviço de chat (ADR 0060). Aditiva: nada vem ligado. O
-- texto das mensagens nunca é guardado, e os segredos do canal ficam no cofre.
CREATE TABLE chat_channels (
    service     text PRIMARY KEY,
    enabled     boolean NOT NULL,
    account     text NOT NULL, -- o app, como o serviço o conhece
    name        text NOT NULL,
    updated_at  timestamptz NOT NULL,
    received_at timestamptz,
    sent_at     timestamptz,
    failed_at   timestamptz,
    failure     text NOT NULL DEFAULT ''
);

-- O código com que a pessoa prova que a conta de chat é dela: um por serviço, usado uma vez.
CREATE TABLE chat_codes (
    user_id    uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    service    text NOT NULL REFERENCES chat_channels (service) ON DELETE CASCADE,
    hash       text NOT NULL UNIQUE, -- SHA-256
    expires_at timestamptz NOT NULL,
    PRIMARY KEY (user_id, service)
);

CREATE TABLE chat_links (
    user_id    uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    service    text NOT NULL REFERENCES chat_channels (service) ON DELETE CASCADE,
    account    text NOT NULL,
    name       text NOT NULL,
    channel    text NOT NULL,
    created_at timestamptz NOT NULL,
    PRIMARY KEY (user_id, service),
    CONSTRAINT chat_links_conta UNIQUE (service, account)
);

-- Um fio por sessão e por pessoa. Some com a conta ligada e com a sandbox.
CREATE TABLE chat_threads (
    id                 text PRIMARY KEY,
    user_id            uuid NOT NULL,
    service            text NOT NULL,
    sandbox_id         text NOT NULL REFERENCES sandboxes (id) ON DELETE CASCADE,
    session            text NOT NULL,
    session_created_at timestamptz NOT NULL,
    channel            text NOT NULL,
    thread             text NOT NULL,
    told_at            timestamptz NOT NULL, -- o último alerta contado
    awaiting           boolean NOT NULL,     -- a pessoa espera a resposta do agente
    muted              boolean NOT NULL,
    FOREIGN KEY (user_id, service) REFERENCES chat_links (user_id, service) ON DELETE CASCADE,
    UNIQUE (user_id, service, sandbox_id, session, session_created_at)
);
CREATE INDEX chat_threads_sandbox ON chat_threads (sandbox_id);
CREATE INDEX chat_threads_fio ON chat_threads (service, channel, thread);

-- As mensagens recebidas, para a mesma não valer duas vezes nem se perder em silêncio.
CREATE TABLE chat_messages (
    service     text NOT NULL,
    id          text NOT NULL,
    account     text NOT NULL,
    channel     text NOT NULL,
    thread      text NOT NULL,
    received_at timestamptz NOT NULL,
    done        boolean NOT NULL DEFAULT false,
    PRIMARY KEY (service, id)
);
CREATE INDEX chat_messages_conta ON chat_messages (service, account, received_at);
CREATE INDEX chat_messages_paradas ON chat_messages (received_at) WHERE NOT done;

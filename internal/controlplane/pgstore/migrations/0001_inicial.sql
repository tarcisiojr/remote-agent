-- Esquema inicial do control plane.

CREATE TABLE users (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    subject     text NOT NULL UNIQUE,
    email       text NOT NULL,
    name        text NOT NULL,
    role        text NOT NULL CHECK (role IN ('admin', 'dev')),
    created_at  timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE web_sessions (
    token_hash  text PRIMARY KEY,
    user_id     uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    expires_at  timestamptz NOT NULL
);
CREATE INDEX web_sessions_expires_idx ON web_sessions (expires_at);

CREATE TABLE sandboxes (
    id            text PRIMARY KEY,
    owner_id      uuid NOT NULL REFERENCES users(id),
    blueprint     text NOT NULL,
    repo_url      text NOT NULL DEFAULT '',
    branch        text NOT NULL DEFAULT '',
    state         text NOT NULL,
    provider_ref  text NOT NULL DEFAULT '',
    last_error    text NOT NULL DEFAULT '',
    created_at    timestamptz NOT NULL DEFAULT now(),
    updated_at    timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX sandboxes_owner_idx ON sandboxes (owner_id);

CREATE TABLE blueprints (
    id               text PRIMARY KEY,
    name             text NOT NULL,
    description      text NOT NULL DEFAULT '',
    image            text NOT NULL,
    session_init     text NOT NULL DEFAULT '',
    context          text NOT NULL DEFAULT '',
    memory_mb        integer NOT NULL DEFAULT 2048,
    template_volume  text NOT NULL DEFAULT '',
    source           text NOT NULL,
    created_by       text NOT NULL DEFAULT '',
    created_at       timestamptz NOT NULL DEFAULT now()
);

-- Auditoria é append-only: a aplicação nunca altera nem apaga linhas.
CREATE TABLE audit_log (
    id        bigserial PRIMARY KEY,
    at        timestamptz NOT NULL DEFAULT now(),
    actor_id  text NOT NULL,
    actor     text NOT NULL,
    action    text NOT NULL,
    target    text NOT NULL,
    detail    text NOT NULL DEFAULT ''
);
CREATE INDEX audit_log_at_idx ON audit_log (at DESC);

-- A miniatura do print, na mesma linha: sai com ele. Nula nos que já existiam, que
-- aparecem inteiros até vencer.
ALTER TABLE sandbox_prints ADD COLUMN thumb bytea CHECK (octet_length(thumb) <= 131072);
ALTER TABLE sandbox_prints ALTER COLUMN thumb SET STORAGE EXTERNAL;

-- Se o agente publica prints sozinho nas tarefas do gatilho; nula, não publica.
ALTER TABLE triggers ADD COLUMN prints jsonb;

-- Os prints publicados em cada MR. A linha é criada antes do envio, para o limite valer com
-- pedidos ao mesmo tempo, e fica quando o print sai: apagá-lo não devolve a vez ao agente.
-- Só reservada, sem sent_at, ela vence. Com sent_at e sem published_at, o comentário pode ter
-- saído sem o servidor confirmar: conta no limite, e upload serve para procurá-lo.
CREATE TABLE print_posts (
    id           text PRIMARY KEY,
    sandbox_id   text NOT NULL REFERENCES sandboxes (id) ON DELETE CASCADE,
    print_id     text NOT NULL,
    ref          text NOT NULL,
    url          text NOT NULL,
    by_agent     boolean NOT NULL,
    created_at   timestamptz NOT NULL,
    sent_at      timestamptz,
    published_at timestamptz,
    upload       text NOT NULL DEFAULT ''
);
CREATE INDEX print_posts_sandbox ON print_posts (sandbox_id, created_at DESC);

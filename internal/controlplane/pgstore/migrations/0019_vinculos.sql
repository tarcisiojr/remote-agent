-- O que está ligado ao trabalho de uma sandbox: MR, PR, documento, cartão...
-- A origem (issue, alerta, agendamento) sai da própria tarefa.
CREATE TABLE sandbox_links (
    sandbox_id text NOT NULL REFERENCES sandboxes(id) ON DELETE CASCADE,
    url        text NOT NULL,
    kind       text NOT NULL,
    source     text NOT NULL DEFAULT '',
    ref        text NOT NULL DEFAULT '',
    title      text NOT NULL DEFAULT '',
    state      text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (sandbox_id, url)
);
CREATE INDEX audit_log_target_idx ON audit_log (target, id DESC);

-- MRs e PRs abertos antes desta versão. Sem estado: não se sabe se já fecharam.
INSERT INTO sandbox_links (sandbox_id, url, kind, source, ref, created_at)
SELECT DISTINCT ON (a.target, a.detail) a.target, a.detail, 'change',
       CASE a.action WHEN 'merge_request.create' THEN 'gitlab' ELSE 'github' END,
       CASE a.action WHEN 'merge_request.create' THEN '!' ELSE '#' END || substring(a.detail from '([0-9]+)$'), a.at
FROM audit_log a JOIN sandboxes s ON s.id = a.target
WHERE a.action IN ('merge_request.create', 'pull_request.create') AND a.detail ~ '^https?://.*/[0-9]+$'
ORDER BY a.target, a.detail, a.id;

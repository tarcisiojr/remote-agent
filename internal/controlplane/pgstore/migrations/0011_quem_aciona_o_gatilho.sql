-- Contas do GitLab ou do GitHub que, além do dono, podem acionar o gatilho.
ALTER TABLE triggers ADD COLUMN allowed_users text[] NOT NULL DEFAULT '{}';

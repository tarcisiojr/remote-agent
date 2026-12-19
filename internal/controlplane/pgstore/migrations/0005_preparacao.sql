-- Script que o agentd roda a cada início da sandbox, antes das sessões.
ALTER TABLE blueprints ADD COLUMN setup text NOT NULL DEFAULT '';
ALTER TABLE blueprint_proposals ADD COLUMN setup text NOT NULL DEFAULT '';

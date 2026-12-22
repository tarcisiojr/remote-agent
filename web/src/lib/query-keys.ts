/**
 * Chaves do cache de consultas. Invalidar uma chave invalida também as que
 * começam por ela: `queryKeys.blueprints` alcança o detalhe de cada blueprint.
 */
export const queryKeys = {
  access: ["access"],
  agents: ["agents"],
  blueprints: ["blueprints"],
  blueprint: (id: string) => ["blueprints", id],
  limits: ["limits"],
  organization: ["organization"],
  networkHosts: ["network", "hosts"],
  networkBlocks: ["network", "blocks"],
  loginOptions: ["login-options"],
  me: ["me"],
  memories: ["memories"],
  memory: (id: string) => ["memories", id],
  notifications: ["notifications"],
  productName: ["product-name"],
  proposals: ["blueprint-proposals"],
  sandboxes: ["sandboxes"],
  schedules: ["schedules"],
  scmAccount: (provider: "gitlab" | "github") => [provider],
  /** Fica sob scmAccount: conectar ou desconectar confere o token de novo. */
  scmPermissions: (provider: "gitlab" | "github") => [provider, "permissions"],
  secrets: ["secrets"],
  tasks: ["tasks"],
  teams: ["teams"],
  teamMembers: (id: string) => ["teams", id, "members"],
  themes: ["themes"],
  triggers: ["triggers"],
  triggerWebhook: (id: string) => ["trigger-webhook", id],
  work: (sandboxId: string) => ["work", sandboxId],
  changes: (sandboxId: string) => ["changes", sandboxId],
  /** Fica sob changes: atualizar as mudanças atualiza os diffs. */
  fileDiff: (sandboxId: string, path: string) => ["changes", sandboxId, path],
}

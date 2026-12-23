/**
 * Chaves do cache de consultas. Invalidar uma chave invalida também as que
 * começam por ela: `queryKeys.blueprints` alcança o detalhe de cada blueprint.
 */
export const queryKeys = {
  access: ["access"],
  agents: ["agents"],
  /** Alcança as regras e as duas listas. */
  apiTokens: ["api-tokens"],
  apiTokenPolicy: ["api-tokens", "policy"],
  myApiTokens: ["api-tokens", "mine"],
  allApiTokens: ["api-tokens", "all"],
  blueprints: ["blueprints"],
  blueprint: (id: string) => ["blueprints", id],
  imageFindings: (id: string, version: number) => ["blueprints", id, "findings", version],
  upkeep: (id: string) => ["blueprints", id, "upkeep"],
  /** Alcança a saída de cada uma. */
  blueprintRuns: (id: string) => ["blueprints", id, "runs"],
  blueprintRun: (id: string, run: string) => ["blueprints", id, "runs", run],
  /** Alcança as exceções, a situação da verificação e da chave e a limpeza. */
  images: ["images"],
  imageExceptions: ["images", "exceptions"],
  imageSecurity: ["images", "security"],
  imageCleanup: ["images", "cleanup"],
  /** Alcança o que depende das contas: permissões, uso e a escolha por repositório. */
  connections: ["connections"],
  teamAccounts: (teamId: string) => ["connections", "team", teamId],
  connectionServers: ["connection-servers"],
  connectionPermissions: (id: string) => ["connections", id, "permissions"],
  connectionUsage: (id: string) => ["connections", id, "usage"],
  connectionMatch: (repoUrl: string, teamId: string, connectionId: string, unattended: boolean, existing: boolean) =>
    ["connections", "match", repoUrl, teamId, connectionId, unattended, existing] as const,
  repoSearch: (term: string, connectionIds: string[], teamId: string) =>
    ["connections", "search", term, connectionIds, teamId] as const,
  limits: ["limits"],
  limitsPreview: (limits: unknown) => ["limits", "preview", limits],
  /** Todas as políticas em vigor; a de cada time vem depois. */
  policy: ["policy"],
  policyOf: (teamId: string) => ["policy", teamId],
  dockerSandboxes: (teamId: string) => ["policy", teamId, "docker"],
  organization: ["organization"],
  organizationRepos: ["organization", "repositories"],
  /** Fora de "blueprints": salvar os arquivos não relê a rede. */
  blueprintNetworks: ["blueprint-network"],
  blueprintNetwork: (id: string) => ["blueprint-network", id],
  /** Tudo da tela de rede de quem administra, e os pedidos. */
  network: ["network"],
  networkRequests: ["network", "requests"],
  networkGrants: ["network", "grants"],
  teamNetwork: (id: string) => ["network", "team", id],
  networkIdentity: ["network", "identity"],
  sandboxNetworks: ["sandbox-network"],
  sandboxNetwork: (sandboxId: string) => ["sandbox-network", sandboxId],
  networkHosts: ["network", "hosts"],
  networkBlocks: ["network", "blocks"],
  loginOptions: ["login-options"],
  me: ["me"],
  memories: ["memories"],
  memory: (id: string) => ["memories", id],
  notifications: ["notifications"],
  productName: ["product-name"],
  /** Alcança tudo o que muda quando um perfil muda, inclusive o "há perfil novo" das sandboxes. */
  profiles: ["profiles"],
  profile: (level: string) => ["profiles", "level", level],
  profileItem: (id: string, version = 0) => ["profiles", "item", id, version],
  profileVersions: (id: string) => ["profiles", "versions", id],
  profilePreview: (teamId: string, blueprint: string) => ["profiles", "preview", teamId, blueprint],
  profilePolicy: ["profiles", "policy"],
  teamProfilePolicy: (teamId: string) => ["profiles", "team-policy", teamId],
  sandboxProfile: (sandboxId: string) => ["profiles", "sandbox", sandboxId],
  proposals: ["blueprint-proposals"],
  sandboxes: ["sandboxes"],
  schedules: ["schedules"],
  secrets: ["secrets"],
  tasks: ["tasks"],
  teams: ["teams"],
  teamMembers: (id: string) => ["teams", id, "members"],
  teamRepos: (id: string) => ["teams", id, "repositories"],
  /** Alcança os convites de todas as sessões. */
  shares: ["shares"],
  sessionShares: (sandboxId: string, session: string) => ["shares", sandboxId, session],
  sharedSessions: ["shared-sessions"],
  handoff: (sandboxId: string) => ["handoff", sandboxId],
  receivedHandoffs: ["received-handoffs"],
  sandboxBrief: (sandboxId: string) => ["sandbox-brief", sandboxId],
  suggestions: (shareId: string) => ["suggestions", shareId],
  themes: ["themes"],
  triggers: ["triggers"],
  triggerReviews: (id: string) => ["trigger-reviews", id],
  triggerBoards: (id: string) => ["trigger-boards", id],
  triggerWebhook: (id: string) => ["trigger-webhook", id],
  /** Alcança as regras, a lista e os históricos. */
  webhooks: ["webhooks"],
  webhookList: ["webhooks", "list"],
  webhookPolicy: ["webhooks", "policy"],
  webhookDeliveries: (id: string) => ["webhooks", "deliveries", id],
  /** Alcança todos os períodos e alcances. */
  usageReports: ["usage"],
  usage: (query: unknown) => ["usage", query] as const,
  /** Alcança o orçamento de cada time. */
  budgets: ["budgets"],
  teamBudget: (teamId: string) => ["budgets", teamId],
  sandboxCost: (sandboxId: string) => ["sandbox-cost", sandboxId],
  work: (sandboxId: string) => ["work", sandboxId],
  changes: (sandboxId: string) => ["changes", sandboxId],
  prints: (sandboxId: string) => ["prints", sandboxId],
  /** Fica sob changes: atualizar as mudanças atualiza os diffs. */
  fileDiff: (sandboxId: string, path: string) => ["changes", sandboxId, path],
}

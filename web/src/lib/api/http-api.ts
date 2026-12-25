import {
  type BoardChoice,
  type CodeReview,
  ApiError,
  type Access,
  type ApiToken,
  type AuditEntry,
  type Blueprint,
  type BrowserPrint,
  type ChatChannel,
  type BusySandbox,
  type BlueprintProposal,
  type BlueprintRun,
  type ImageException,
  type ImageFinding,
  type Connection,
  type LoginPlace,
  type LoginProvider,
  type Memory,
  type NetworkBlock,
  type NetworkGrant,
  type Agent,
  type NetworkHost,
  type NetworkRequest,
  type OwnMcpLogin,
  type OrgTheme,
  type Page,
  type Person,
  type PlatformApi,
  type Playbook,
  type ProfileVersion,
  type SandboxInfo,
  type Recording,
  type SessionShare,
  type StoredRecording,
  type QueueItem,
  type ReceivedHandoff,
  type Split,
  type SandboxBrief,
  type SandboxPrompt,
  type SharedAttachment,
  type SharedSession,
  type Suggestion,
  type Task,
  type Team,
  type TeamMember,
  type TeamPolicy,
  type Schedule,
  type Trigger,
  type UsablePlaybook,
  type UploadResult,
  type UsageQuery,
  type Webhook,
  type WebhookDelivery,
} from "./types"

/** Prefixo das chamadas ao control plane; o servidor de desenvolvimento faz o proxy. */
export const API_BASE = "/api"

/** Tamanho máximo de anexo aceito (25 MiB). */
export const MAX_UPLOAD_BYTES = 25 * 1024 * 1024

/**
 * Cabeçalho exigido pelo control plane em toda requisição que altera estado.
 * Sites externos não conseguem enviá-lo sem CORS, o que bloqueia CSRF.
 */
export const CSRF_HEADER = { "X-Requested-With": "remote-agents" }

interface ErrorEnvelope {
  error?: { code?: string; message?: string; requestId?: string; sandboxes?: BusySandbox[] }
}

/**
 * Faz a requisição e converte respostas de erro em ApiError.
 * Falhas de rede viram ApiError com código "network".
 */
async function send(path: string, init: RequestInit | undefined, fetcher: typeof fetch): Promise<Response> {
  let res: Response
  try {
    res = await fetcher(`${API_BASE}${path}`, init)
  } catch {
    throw new ApiError(0, "network", "Não foi possível falar com a plataforma.")
  }
  if (!res.ok) {
    const body = (await res.json().catch(() => ({}))) as ErrorEnvelope
    const message = body.error?.message ?? `A plataforma respondeu ${res.status}.`
    // Em falha da plataforma, o número do pedido acha o motivo nos registros dela.
    const id = res.status === 500 ? body.error?.requestId : undefined
    throw new ApiError(
      res.status,
      body.error?.code ?? "http_error",
      id ? `${message} (pedido ${id})` : message,
      body.error?.sandboxes
    )
  }
  return res
}

/** Faz a requisição e lê o JSON da resposta. */
export async function request<T>(path: string, init?: RequestInit, fetcher: typeof fetch = fetch): Promise<T> {
  const res = await send(path, init, fetcher)
  // 204 e 202 sem corpo não trazem JSON.
  const text = res.status === 204 ? "" : await res.text()
  return (text ? JSON.parse(text) : undefined) as T
}

/** Requisição que altera estado: método, corpo JSON opcional e cabeçalho anti-CSRF. */
function mutate<T>(path: string, method: string, body: unknown, fetcher: typeof fetch): Promise<T> {
  const init: RequestInit = { method, headers: { ...CSRF_HEADER } }
  if (body !== undefined) {
    init.headers = { ...CSRF_HEADER, "Content-Type": "application/json" }
    init.body = JSON.stringify(body)
  }
  return request<T>(path, init, fetcher)
}

interface ListEnvelope<T> {
  results: T[]
  meta: { page: { nextCursor: string | null } }
}

/** Uma página de uma lista que cresce sem limite, do começo ou a partir do cursor. */
async function listPage<T>(path: string, cursor: string | undefined, fetcher: typeof fetch): Promise<Page<T>> {
  const query = cursor ? `?${new URLSearchParams({ _cursor: cursor })}` : ""
  const { results, meta } = await request<ListEnvelope<T>>(path + query, undefined, fetcher)
  return { items: results, nextCursor: meta.page.nextCursor }
}

/** Lista pequena inteira, seguindo os cursores. */
async function listAll<T>(path: string, fetcher: typeof fetch): Promise<T[]> {
  const all: T[] = []
  let cursor: string | null = null
  do {
    const query: URLSearchParams = new URLSearchParams({ _limit: "200", ...(cursor && { _cursor: cursor }) })
    const { results, meta }: ListEnvelope<T> = await request(`${path}?${query}`, undefined, fetcher)
    all.push(...results)
    cursor = meta.page.nextCursor
  } while (cursor)
  return all
}

/** Nas regras do editor, o campo ausente fica como está: para voltar a herdar, é preciso dizer. */
const toSend = ({ sandbox, ...policy }: TeamPolicy) => ({
  ...policy,
  sandbox: sandbox && {
    ...sandbox,
    editor: sandbox.editor ?? null,
    editorSeconds: sandbox.editorSeconds ?? null,
    webEditor: sandbox.webEditor ?? null,
    webEditorSeconds: sandbox.webEditorSeconds ?? null,
    webEditorMemoryMb: sandbox.webEditorMemoryMb ?? null,
  },
})
const team = (id: string) => `/v1/teams/${encodeURIComponent(id)}`
const webhook = (id: string) => `/v1/webhooks/${encodeURIComponent(id)}`
const connections = (teamId?: string) => (teamId ? `${team(teamId)}/connections` : "/v1/connections")
const authorization = (id: string) => `/v1/connection-authorizations/${encodeURIComponent(id)}`
const connection = (id: string, teamId?: string) => `${connections(teamId)}/${encodeURIComponent(id)}`
const profile = (level: string) => `/v1/profiles/${encodeURIComponent(level)}`
const profileItem = (id: string) => `/v1/profile-items/${encodeURIComponent(id)}`
const mcpServer = (id: string) => `/v1/mcp-servers/${encodeURIComponent(id)}`
const blueprint = (id: string) => `/v1/blueprints/${encodeURIComponent(id)}`
const sbx = (id: string) => `/v1/sandboxes/${encodeURIComponent(id)}`

const usage = (query: UsageQuery) => new URLSearchParams(Object.entries(query).filter(([, value]) => value))

const sharedSession = (shareId: string) => `/v1/shared-sessions/${encodeURIComponent(shareId)}`
const received = (shareId: string) => `/v1/shared-sessions/${encodeURIComponent(shareId)}/suggestions`
const control = (sandboxId: string, shareId: string) =>
  `${sbx(sandboxId)}/shares/${encodeURIComponent(shareId)}/control`
const suggestion = (sandboxId: string, id: string) => `${sbx(sandboxId)}/suggestions/${encodeURIComponent(id)}`
const printPath = (print: BrowserPrint) => `${sbx(print.sandboxId)}/prints/${encodeURIComponent(print.id)}`
const handoff = (sandboxId: string) => `${sbx(sandboxId)}/handoff`
const receivedHandoff = (id: string) => `/v1/handoffs/${encodeURIComponent(id)}`
const split = (id: string) => `/v1/splits/${encodeURIComponent(id)}`
const shares = (sandboxId: string, session: string) =>
  `${sbx(sandboxId)}/sessions/${encodeURIComponent(session)}/shares`

const recording = (sandboxId: string, session: string) =>
  `${sbx(sandboxId)}/sessions/${encodeURIComponent(session)}/recording`
const recordings = (id: string) => `/v1/recordings/${encodeURIComponent(id)}`

/** Cria a implementação da API que conversa com o control plane. */
export function createHttpApi(fetcher: typeof fetch = fetch): PlatformApi {
  return {
    me: () => request("/v1/me", undefined, fetcher),
    logout: () => mutate("/auth/logout", "POST", undefined, fetcher),
    getLoginOptions: () => request("/auth/options", undefined, fetcher),
    loginWithPassword: (email, password, newPassword) =>
      mutate("/auth/password", "POST", { email, password, newPassword }, fetcher),
    startLoginFactor: () => mutate("/auth/second-factor/setup", "POST", undefined, fetcher),
    finishLogin: (code) => mutate("/auth/second-factor", "POST", { code }, fetcher),
    getSecondFactor: () => request("/v1/me/second-factor", undefined, fetcher),
    startSecondFactor: (password, code) => mutate("/v1/me/second-factor", "POST", { password, code }, fetcher),
    confirmSecondFactor: (code, revokeTokens) =>
      mutate("/v1/me/second-factor/confirm", "POST", { code, revokeTokens }, fetcher),
    renewRecoveryCodes: (password, code) =>
      mutate("/v1/me/second-factor/recovery-codes", "POST", { password, code }, fetcher),
    disableSecondFactor: (password, code) =>
      mutate("/v1/me/second-factor/disable", "POST", { password, code }, fetcher),
    changePassword: (current, next, revokeTokens = false) =>
      mutate("/v1/me/password", "PUT", { current, new: next, revokeTokens }, fetcher),
    getLoginTime: () => request("/v1/me/login", undefined, fetcher),
    touchLogin: () => mutate("/v1/me/login/activity", "POST", undefined, fetcher),
    getAgentLogins: () => request("/v1/agent-logins", undefined, fetcher),
    confirmAgentLogin: (agent, account) =>
      mutate(`/v1/agent-logins/${encodeURIComponent(agent)}/confirm`, "POST", { account }, fetcher),
    eraseAgentLogin: (agent, account) =>
      mutate(`/v1/agent-logins/${encodeURIComponent(agent)}/erase`, "POST", { account }, fetcher),
    listLoginPlaces: () => listAll<LoginPlace>("/v1/me/logins", fetcher),
    endLoginPlace: (id) => mutate(`/v1/me/logins/${encodeURIComponent(id)}`, "DELETE", undefined, fetcher),
    endLoginPlaces: (others) => mutate(`/v1/me/logins${others ? "?others=true" : ""}`, "DELETE", undefined, fetcher),
    getLimits: () => request("/v1/limits", undefined, fetcher),
    listAgents: async () => (await request<{ items: Agent[] }>("/v1/agents", undefined, fetcher)).items,
    setAgents: (settings) => mutate("/v1/agents", "PUT", settings, fetcher),
    resetAgents: () => mutate("/v1/agents", "DELETE", undefined, fetcher),
    createAgent: (agent) => mutate("/v1/agents/custom", "POST", agent, fetcher),
    updateAgent: (id, agent) => mutate(`/v1/agents/custom/${encodeURIComponent(id)}`, "PUT", agent, fetcher),
    deleteAgent: (id) => mutate(`/v1/agents/custom/${encodeURIComponent(id)}`, "DELETE", undefined, fetcher),
    listNetworkHosts: () => listAll<NetworkHost>("/v1/network/hosts", fetcher),
    allowNetworkHost: (host) => mutate("/v1/network/hosts", "POST", { host }, fetcher),
    removeNetworkHost: (host) => mutate(`/v1/network/hosts/${encodeURIComponent(host)}`, "DELETE", undefined, fetcher),
    listNetworkBlocks: () => listAll<NetworkBlock>("/v1/network/blocks", fetcher),
    getNetworkIdentity: () => request("/v1/network/identity", undefined, fetcher),
    listNetworkRequests: () => listAll<NetworkRequest>("/v1/network/requests", fetcher),
    requestNetworkHost: (req) => mutate("/v1/network/requests", "POST", req, fetcher),
    withdrawNetworkRequest: (id) =>
      mutate(`/v1/network/requests/${encodeURIComponent(id)}`, "DELETE", undefined, fetcher),
    approveNetworkRequest: (id, approval) =>
      mutate(`/v1/network/requests/${encodeURIComponent(id)}/approve`, "POST", approval, fetcher),
    rejectNetworkRequest: (id, note) =>
      mutate(`/v1/network/requests/${encodeURIComponent(id)}/reject`, "POST", { note }, fetcher),
    listNetworkGrants: () => listAll<NetworkGrant>("/v1/network/grants", fetcher),
    revokeNetworkGrant: (blueprintId, host) =>
      mutate(
        `/v1/network/grants/${encodeURIComponent(blueprintId)}/${encodeURIComponent(host)}`,
        "DELETE",
        undefined,
        fetcher
      ),
    getTeamNetwork: (id) => request(`/v1/teams/${encodeURIComponent(id)}/network`, undefined, fetcher),
    revokeTeamHost: (id, host) =>
      mutate(`/v1/teams/${encodeURIComponent(id)}/network/${encodeURIComponent(host)}`, "DELETE", undefined, fetcher),
    getSandboxNetwork: (id) => request(`/v1/sandboxes/${encodeURIComponent(id)}/network`, undefined, fetcher),
    previewLimits: (limits) => mutate("/v1/limits/preview", "POST", limits, fetcher),
    getPolicy: (teamId) =>
      request(`/v1/policy${teamId ? `?${new URLSearchParams({ teamId })}` : ""}`, undefined, fetcher),
    async countDockerSandboxes(teamId) {
      const query = teamId ? `?${new URLSearchParams({ teamId })}` : ""
      const { sandboxes } = await request<{ sandboxes: number }>(`/v1/policy/docker${query}`, undefined, fetcher)
      return sandboxes
    },
    countWebEditors: (teamId) =>
      request(`/v1/policy/web-editor${teamId ? `?${new URLSearchParams({ teamId })}` : ""}`, undefined, fetcher),
    setLimits: (limits) => mutate("/v1/limits", "PUT", limits, fetcher),
    resetLimits: () => mutate("/v1/limits", "DELETE", undefined, fetcher),
    async getAccess() {
      const [settings, providers, people] = await Promise.all([
        request<Omit<Access, "providers" | "people">>("/v1/access", undefined, fetcher),
        listAll<LoginProvider>("/v1/access/providers", fetcher),
        listAll<Person>("/v1/access/people", fetcher),
      ])
      return { ...settings, providers, people }
    },
    setLocalLogin: (enabled) => mutate("/v1/access", "PATCH", { local: enabled }, fetcher),
    saveLoginProvider: (id, req) =>
      id
        ? mutate(`/v1/access/providers/${encodeURIComponent(id)}`, "PUT", req, fetcher)
        : mutate("/v1/access/providers", "POST", req, fetcher),
    deleteLoginProvider: (id) => mutate(`/v1/access/providers/${encodeURIComponent(id)}`, "DELETE", undefined, fetcher),
    getLoginGroups: (provider) => request(`/v1/access/groups/${encodeURIComponent(provider)}`, undefined, fetcher),
    setLoginGroups: (provider, groups) =>
      mutate(`/v1/access/groups/${encodeURIComponent(provider)}`, "PUT", groups, fetcher),
    getDirectory: (provider) => request(`/v1/access/scim/${encodeURIComponent(provider)}`, undefined, fetcher),
    setDirectory: (provider, req) => mutate(`/v1/access/scim/${encodeURIComponent(provider)}`, "PUT", req, fetcher),
    createDirectoryToken: (provider, expiresInDays) =>
      mutate(`/v1/access/scim/${encodeURIComponent(provider)}/tokens`, "POST", { expiresInDays }, fetcher),
    revokeDirectoryToken: (provider, id) =>
      mutate(
        `/v1/access/scim/${encodeURIComponent(provider)}/tokens/${encodeURIComponent(id)}`,
        "DELETE",
        undefined,
        fetcher
      ),
    createPerson: (req) => mutate("/v1/access/people", "POST", req, fetcher),
    setPersonAccess: (id, access) => mutate(`/v1/access/people/${encodeURIComponent(id)}`, "PUT", access, fetcher),
    resetPersonPassword: (id) =>
      mutate(`/v1/access/people/${encodeURIComponent(id)}/password`, "POST", undefined, fetcher),
    resetPersonSecondFactor: (id) =>
      mutate(`/v1/access/people/${encodeURIComponent(id)}/second-factor`, "DELETE", undefined, fetcher),
    endPersonLogins: (id) => mutate(`/v1/access/people/${encodeURIComponent(id)}/logins`, "DELETE", undefined, fetcher),
    listApiTokens: () => listAll<ApiToken>("/v1/tokens", fetcher),
    listAllApiTokens: () => listAll<ApiToken>("/v1/access/tokens", fetcher),
    createApiToken: (req) => mutate("/v1/tokens", "POST", req, fetcher),
    revokeApiToken: (id) => mutate(`/v1/tokens/${encodeURIComponent(id)}`, "DELETE", undefined, fetcher),
    getApiTokenPolicy: () => request("/v1/token-policy", undefined, fetcher),
    setApiTokenPolicy: (policy) => mutate("/v1/token-policy", "PUT", policy, fetcher),
    listWebhooks: () => listAll<Webhook>("/v1/webhooks", fetcher),
    createWebhook: (req) => mutate("/v1/webhooks", "POST", req, fetcher),
    updateWebhook: (id, patch) => mutate(webhook(id), "PATCH", patch, fetcher),
    deleteWebhook: (id) => mutate(webhook(id), "DELETE", undefined, fetcher),
    rotateWebhookSecret: (id) => mutate(`${webhook(id)}/secret`, "POST", undefined, fetcher),
    pingWebhook: (id) => mutate(`${webhook(id)}/ping`, "POST", undefined, fetcher),
    listWebhookDeliveries: (id, cursor) => listPage<WebhookDelivery>(`${webhook(id)}/deliveries`, cursor, fetcher),
    resendWebhookDelivery: (id, deliveryId) =>
      mutate(`${webhook(id)}/deliveries/${encodeURIComponent(deliveryId)}/resend`, "POST", undefined, fetcher),
    getWebhookPolicy: () => request("/v1/webhook-policy", undefined, fetcher),
    setWebhookPolicy: (policy) => mutate("/v1/webhook-policy", "PUT", policy, fetcher),
    getOrganization: () => request("/v1/organization", undefined, fetcher),
    setOrganization: (organization) =>
      mutate("/v1/organization", "PUT", { ...organization, policy: toSend(organization.policy) }, fetcher),
    listTeams: () => listAll<Team>("/v1/teams", fetcher),
    createTeam: (name) => mutate("/v1/teams", "POST", { name }, fetcher),
    exportPolicy: () => request("/v1/organization/policy-file", undefined, fetcher),
    comparePolicy: (source) => mutate("/v1/organization/policy-file/compare", "POST", source, fetcher),
    applyPolicy: (source, revision) =>
      mutate("/v1/organization/policy-file/apply", "POST", { ...source, revision }, fetcher),
    getOrganizationRepos: () => request("/v1/organization/repositories", undefined, fetcher),
    setOrganizationRepos: (change) => mutate("/v1/organization/repositories", "PUT", change, fetcher),
    getOrganizationReposImpact: (rule) => mutate("/v1/organization/repositories/impact", "POST", rule, fetcher),
    getTeamRepos: (id) => request(`${team(id)}/repositories`, undefined, fetcher),
    setTeamRepos: (id, change) => mutate(`${team(id)}/repositories`, "PUT", change, fetcher),
    getTeamReposImpact: (id, rule) => mutate(`${team(id)}/repositories/impact`, "POST", rule, fetcher),
    updateTeam: (id, { name, policy, revision }) => 
      mutate(team(id), "PUT", { name, policy: toSend(policy), revision }, fetcher),
    deleteTeam: (id) => mutate(team(id), "DELETE", undefined, fetcher),
    listTeamMembers: (teamId) => listAll<TeamMember>(`${team(teamId)}/members`, fetcher),
    addTeamMember: (teamId, email, role) => mutate(`${team(teamId)}/members`, "POST", { email, role }, fetcher),
    setTeamMember: (teamId, userId, role) =>
      mutate(`${team(teamId)}/members/${encodeURIComponent(userId)}`, "PUT", { role }, fetcher),
    removeTeamMember: (teamId, userId) =>
      mutate(`${team(teamId)}/members/${encodeURIComponent(userId)}`, "DELETE", undefined, fetcher),
    listBlueprints() {
      return listAll<Blueprint>("/v1/blueprints", fetcher)
    },
    listSandboxes() {
      return listAll<SandboxInfo>("/v1/sandboxes", fetcher)
    },
    async getProductName() {
      return (await request<{ productName: string }>("/branding", undefined, fetcher)).productName
    },
    listThemes() {
      return listAll<OrgTheme>("/v1/themes", fetcher)
    },
    installTheme: (manifest) =>
      request(
        "/v1/themes",
        { method: "POST", headers: { ...CSRF_HEADER, "Content-Type": "application/json" }, body: manifest },
        fetcher
      ),
    activateTheme: (id) => mutate("/v1/themes/active", "PUT", { id: id ?? "" }, fetcher),
    deleteTheme: (id) => mutate(`/v1/themes/${encodeURIComponent(id)}`, "DELETE", undefined, fetcher),
    themeCssUrl: (id) => `${API_BASE}${id ? `/v1/themes/${encodeURIComponent(id)}` : ""}/theme.css`,
    listAudit(cursor) {
      return listPage<AuditEntry>("/v1/audit", cursor, fetcher)
    },
    exportAudit: async ({ format, from, before }) => {
      const query = new URLSearchParams({ format, at__gte: from, at__lt: before })
      return (await send(`/v1/audit/export?${query}`, undefined, fetcher)).blob()
    },
    getRetention: () => request("/v1/retention", undefined, fetcher),
    previewRetention: ({ auditDays, taskDays, usageDays }) =>
      mutate("/v1/retention/preview", "POST", { auditDays, taskDays, usageDays }, fetcher),
    setRetention: (next, confirm) => mutate("/v1/retention", "PUT", { ...next, confirm }, fetcher),
    getUsage: (query) => request(`/v1/usage?${usage(query)}`, undefined, fetcher),
    exportUsage: async (query) => (await send(`/v1/usage/export?${usage(query)}`, undefined, fetcher)).blob(),
    getBudgets: () => request("/v1/budgets", undefined, fetcher),
    setUsagePrice: (price, confirmCurrency) =>
      mutate("/v1/budgets/price", "PUT", { ...price, confirmCurrency }, fetcher),
    deleteUsagePrice: () => mutate("/v1/budgets/price", "DELETE", undefined, fetcher),
    getTeamBudget: (teamId) => request(`${team(teamId)}/budget`, undefined, fetcher),
    setTeamBudget: (teamId, change) => mutate(`${team(teamId)}/budget`, "PUT", change, fetcher),
    deleteTeamBudget: (teamId) => mutate(`${team(teamId)}/budget`, "DELETE", undefined, fetcher),
    getSandboxCost: (sandboxId) => request(`${sbx(sandboxId)}/cost`, undefined, fetcher),
    saveBlueprint: (sandboxId, req) => mutate(`${sbx(sandboxId)}/blueprints`, "POST", req, fetcher),
    deleteBlueprint: (id) => mutate(`/v1/blueprints/${encodeURIComponent(id)}`, "DELETE", undefined, fetcher),
    getBlueprintNetwork: (id) => request(`/v1/blueprints/${encodeURIComponent(id)}/network`, undefined, fetcher),
    setBlueprintNetwork: (id, list) => mutate(`/v1/blueprints/${encodeURIComponent(id)}/network`, "PUT", list, fetcher),
    clearBlueprintNetwork: (id, revision) =>
      mutate(`/v1/blueprints/${encodeURIComponent(id)}/network?revision=${revision}`, "DELETE", undefined, fetcher),
    getBlueprint: (id) => request(`/v1/blueprints/${encodeURIComponent(id)}`, undefined, fetcher),
    updateBlueprint: (id, req) => mutate(`/v1/blueprints/${encodeURIComponent(id)}`, "PUT", req, fetcher),
    duplicateBlueprint: (id) =>
      mutate(`/v1/blueprints/${encodeURIComponent(id)}/duplicate`, "POST", undefined, fetcher),
    restoreBlueprint: (id) => mutate(`/v1/blueprints/${encodeURIComponent(id)}/versions`, "DELETE", undefined, fetcher),
    getUpkeep: (id) => request(`${blueprint(id)}/upkeep`, undefined, fetcher),
    setUpkeep: (id, req) => mutate(`${blueprint(id)}/upkeep`, "PUT", req, fetcher),
    getSavedWorkspace: (id) => request(`${blueprint(id)}/workspace`, undefined, fetcher),
    listRuns: (id) => listAll<BlueprintRun>(`${blueprint(id)}/runs`, fetcher),
    getRun: (id, run) => request(`${blueprint(id)}/runs/${encodeURIComponent(run)}`, undefined, fetcher),
    startRun: (id, kind, testRepo) => mutate(`${blueprint(id)}/runs`, "POST", { kind, testRepo }, fetcher),
    cancelRun: (id, run) => mutate(`${blueprint(id)}/runs/${encodeURIComponent(run)}`, "DELETE", undefined, fetcher),
    listImageFindings: (id, version) =>
      listAll<ImageFinding>(`/v1/blueprints/${encodeURIComponent(id)}/versions/${version}/findings`, fetcher),
    scanBlueprint: (id, version) =>
      mutate(`/v1/blueprints/${encodeURIComponent(id)}/versions/${version}/scan`, "POST", undefined, fetcher),
    listImageExceptions: () => listAll<ImageException>("/v1/image-exceptions", fetcher),
    createImageException: (req) => mutate("/v1/image-exceptions", "POST", req, fetcher),
    revokeImageException: (id) =>
      mutate(`/v1/image-exceptions/${encodeURIComponent(id)}`, "DELETE", undefined, fetcher),
    getImageSecurity: () => request("/v1/image-security", undefined, fetcher),
    rotateSigningKey: (leaked) => mutate("/v1/image-security/signing-key/rotate", "POST", { leaked }, fetcher),
    getImageCleanup: () => request("/v1/image-cleanup", undefined, fetcher),
    setImageCleanup: (settings) => mutate("/v1/image-cleanup", "PUT", settings, fetcher),
    deleteImageLeftover: (ref) =>
      mutate(`/v1/image-cleanup/leftovers?ref=${encodeURIComponent(ref)}`, "DELETE", undefined, fetcher),
    compactRegistry: () => mutate("/v1/image-cleanup/compact", "POST", undefined, fetcher),
    listProposals() {
      return listAll<BlueprintProposal>("/v1/blueprint-proposals", fetcher)
    },
    approveProposal: (id, testRepo) =>
      mutate(
        `/v1/blueprint-proposals/${encodeURIComponent(id)}/approve${testRepo ? `?testRepo=${encodeURIComponent(testRepo)}` : ""}`,
        "POST",
        undefined,
        fetcher
      ),
    rejectProposal: (id) => mutate(`/v1/blueprint-proposals/${encodeURIComponent(id)}`, "DELETE", undefined, fetcher),
    createSandbox: (req) => mutate("/v1/sandboxes", "POST", req, fetcher),
    suspendSandbox: (id) => mutate(`${sbx(id)}/suspend`, "POST", undefined, fetcher),
    resumeSandbox: (id) => mutate(`${sbx(id)}/resume`, "POST", undefined, fetcher),
    deleteSandbox: (id) => mutate(sbx(id), "DELETE", undefined, fetcher),
    createSession: (sandboxId, name, agent, options = {}) =>
      mutate(
        `${sbx(sandboxId)}/sessions`,
        "POST",
        { ...(name && { name }), ...(agent && { agent }), ...options },
        fetcher
      ),
    killSession: (sandboxId, name) =>
      mutate(`${sbx(sandboxId)}/sessions/${encodeURIComponent(name)}`, "DELETE", undefined, fetcher),
    listConnections: () => listAll<Connection>("/v1/connections", fetcher),
    getConnectionOptions: () => request("/v1/connections/servers", undefined, fetcher),
    startAuthorization: (req) => mutate("/v1/connection-authorizations", "POST", req, fetcher),
    getAuthorization: (id) => request(authorization(id), undefined, fetcher),
    confirmAuthorization: (id) => mutate(`${authorization(id)}/confirm`, "POST", undefined, fetcher),
    cancelAuthorization: (id) => mutate(authorization(id), "DELETE", undefined, fetcher),
    listCodeApps: () => request("/v1/code-apps", undefined, fetcher),
    createCodeApp: (req) => mutate("/v1/code-apps", "POST", req, fetcher),
    updateCodeApp: (id, patch) => mutate(`/v1/code-apps/${encodeURIComponent(id)}`, "PATCH", patch, fetcher),
    deleteCodeApp: (id) => mutate(`/v1/code-apps/${encodeURIComponent(id)}`, "DELETE", undefined, fetcher),
    listTeamAccounts: (teamId) => request(connections(teamId), undefined, fetcher),
    listTeamInstallations: (teamId) => request(`${team(teamId)}/installations`, undefined, fetcher),
    listInstallationRepositories: (teamId, { appId, installationId }) =>
      request(
        `${team(teamId)}/installations/${installationId}/repositories?${new URLSearchParams({ appId })}`,
        undefined,
        fetcher
      ),
    installTeamAccount: (teamId, req) => mutate(`${team(teamId)}/installations`, "POST", req, fetcher),
    reinstallTeamAccount: (teamId, id, req) => mutate(`${connection(id, teamId)}/installation`, "PUT", req, fetcher),
    createConnection: (req, teamId) => mutate(connections(teamId), "POST", req, fetcher),
    updateConnection: (id, patch, teamId) => mutate(connection(id, teamId), "PATCH", patch, fetcher),
    deleteConnection: (id, teamId) => mutate(connection(id, teamId), "DELETE", undefined, fetcher),
    getConnectionPermissions: (id, teamId) => request(`${connection(id, teamId)}/permissions`, undefined, fetcher),
    getConnectionUsage: (id, teamId) => request(`${connection(id, teamId)}/usage`, undefined, fetcher),
    getConnectionImpact: (id, rule, teamId) =>
      mutate(`${connection(id, teamId)}/repositories/impact`, "POST", rule, fetcher),
    searchRepositories: (id, { term, page, teamId = "" }, accountTeamId) =>
      request(
        `${connection(id, accountTeamId)}/repositories?${new URLSearchParams({ search: term, page: String(page), teamId })}`,
        undefined,
        fetcher
      ),
    matchConnection: (repoUrl, { teamId = "", connectionId = "", unattended = false, existing = false } = {}) =>
      request(
        `/v1/connections/match?${new URLSearchParams({ repoUrl, teamId, connectionId, ...(unattended && { unattended: "true" }), ...(existing && { existing: "true" }) })}`,
        undefined,
        fetcher
      ),
    getNotifications: () => request("/v1/notifications", undefined, fetcher),
    connectGoogleChat: (url) => mutate("/v1/notifications/google-chat", "PUT", { url }, fetcher),
    disconnectGoogleChat: () => mutate("/v1/notifications/google-chat", "DELETE", undefined, fetcher),
    listChatChannels: async () =>
      (await request<{ items: ChatChannel[] }>("/v1/chat/channels", undefined, fetcher)).items,
    setChatChannel: (service, req) => mutate(`/v1/chat/channels/${service}`, "PUT", req, fetcher),
    testChatChannel: (service) => mutate(`/v1/chat/channels/${service}/test`, "POST", undefined, fetcher),
    deleteChatChannel: (service) => mutate(`/v1/chat/channels/${service}`, "DELETE", undefined, fetcher),
    listChatAccounts: () => request("/v1/chat/accounts", undefined, fetcher),
    createChatCode: (service) => mutate(`/v1/chat/accounts/${service}/code`, "POST", undefined, fetcher),
    unlinkChatAccount: (service) => mutate(`/v1/chat/accounts/${service}`, "DELETE", undefined, fetcher),
    async listSecrets() {
      return (await listAll<{ name: string }>("/v1/secrets", fetcher)).map((s) => s.name)
    },
    putSecret: (name, value) => mutate(`/v1/secrets/${encodeURIComponent(name)}`, "PUT", { value }, fetcher),
    deleteSecret: (name) => mutate(`/v1/secrets/${encodeURIComponent(name)}`, "DELETE", undefined, fetcher),
    listVariables: () => request("/v1/variables", undefined, fetcher),
    putVariable: (req) => mutate("/v1/variables", "PUT", req, fetcher),
    deleteVariable: (id) => mutate(`/v1/variables/${encodeURIComponent(id)}`, "DELETE", undefined, fetcher),
    listTeamVariables: (teamId) => request(`${team(teamId)}/variables`, undefined, fetcher),
    putTeamVariable: (teamId, req) => mutate(`${team(teamId)}/variables`, "PUT", req, fetcher),
    deleteTeamVariable: (teamId, id) =>
      mutate(`${team(teamId)}/variables/${encodeURIComponent(id)}`, "DELETE", undefined, fetcher),
    getSandboxVariables: (sandboxId) => request(`${sbx(sandboxId)}/variables`, undefined, fetcher),
    freeSandboxVariable: (sandboxId, name) =>
      mutate(`${sbx(sandboxId)}/variables/${encodeURIComponent(name)}`, "PUT", undefined, fetcher),
    holdSandboxVariable: (sandboxId, name) =>
      mutate(`${sbx(sandboxId)}/variables/${encodeURIComponent(name)}`, "DELETE", undefined, fetcher),
    listSchedules() {
      return listAll<Schedule>("/v1/schedules", fetcher)
    },
    saveSchedule: (id, req) =>
      id
        ? mutate(`/v1/schedules/${encodeURIComponent(id)}`, "PUT", req, fetcher)
        : mutate("/v1/schedules", "POST", req, fetcher),
    runSchedule: (id) => mutate(`/v1/schedules/${encodeURIComponent(id)}/run`, "POST", undefined, fetcher),
    deleteSchedule: (id) => mutate(`/v1/schedules/${encodeURIComponent(id)}`, "DELETE", undefined, fetcher),
    listTriggers() {
      return listAll<Trigger>("/v1/triggers", fetcher)
    },
    createTrigger: (req) => mutate("/v1/triggers", "POST", req, fetcher),
    getTriggerWebhook: (id) => request(`/v1/triggers/${encodeURIComponent(id)}/webhook`, undefined, fetcher),
    updateTrigger: (id, patch) => mutate(`/v1/triggers/${encodeURIComponent(id)}`, "PATCH", patch, fetcher),
    listReviews: (id) => listAll<CodeReview>(`/v1/triggers/${encodeURIComponent(id)}/reviews`, fetcher),
    listBoards: (id) => listAll<BoardChoice>(`/v1/triggers/${encodeURIComponent(id)}/boards`, fetcher),
    checkFlow: (id, req) => mutate(`/v1/triggers/${encodeURIComponent(id)}/flow/check`, "POST", req, fetcher),
    setFlow: (id, req) => mutate(`/v1/triggers/${encodeURIComponent(id)}/flow`, "PUT", req, fetcher),
    clearFlow: (id) => mutate(`/v1/triggers/${encodeURIComponent(id)}/flow`, "DELETE", undefined, fetcher),
    async listMemories() {
      const [{ enabled }, items] = await Promise.all([
        request<{ enabled: boolean }>("/v1/memory-settings", undefined, fetcher),
        listAll<Memory>("/v1/memories", fetcher),
      ])
      return { enabled, items }
    },
    setMemoryEnabled: (enabled) => mutate("/v1/memory-settings", "PUT", { enabled }, fetcher),
    getMemory: (id) => request(`/v1/memories/${encodeURIComponent(id)}`, undefined, fetcher),
    createMemory: (req) => mutate("/v1/memories", "POST", req, fetcher),
    updateMemory: (id, req) => mutate(`/v1/memories/${encodeURIComponent(id)}`, "PUT", req, fetcher),
    deleteMemory: (id) => mutate(`/v1/memories/${encodeURIComponent(id)}`, "DELETE", undefined, fetcher),
    getProfile: (level) => request(profile(level), undefined, fetcher),
    saveInstructions: (level, text, version) =>
      mutate(`${profile(level)}/instructions`, "PUT", { text, version }, fetcher),
    createSkill: (level, files) => mutate(`${profile(level)}/skills`, "POST", { files }, fetcher),
    async importSkill(level, file) {
      const { files } = await request<{ files: Record<string, string> }>(
        `${profile(level)}/imports`,
        { method: "POST", body: file, headers: { ...CSRF_HEADER, "Content-Type": "application/octet-stream" } },
        fetcher
      )
      return files
    },
    getProfileItem: (id, version) =>
      request(`${profileItem(id)}${version ? `?version=${version}` : ""}`, undefined, fetcher),
    listPlaybooks: async () =>
      (await request<{ playbooks: UsablePlaybook[] }>("/v1/playbooks", undefined, fetcher)).playbooks,
    listPlaybookExamples: async () =>
      (await request<{ playbooks: Playbook[] }>("/v1/playbook-examples", undefined, fetcher)).playbooks,
    createPlaybook: (level, playbook) => mutate(`${profile(level)}/playbooks`, "POST", playbook, fetcher),
    updatePlaybook: (id, playbook, version) =>
      mutate(`${profileItem(id)}/playbook`, "PUT", { playbook, version }, fetcher),
    renderPlaybook: async (id, req) =>
      (await mutate<{ text: string }>(`${profileItem(id)}/render`, "POST", req, fetcher)).text,
    getPlaybookUses: (id) => request(`${profileItem(id)}/uses`, undefined, fetcher),
    updateSkill: (id, files, version) => mutate(profileItem(id), "PUT", { files, version }, fetcher),
    setSkillState: (id, state) => mutate(`${profileItem(id)}/state`, "PUT", state, fetcher),
    deleteProfileItem: (id) => mutate(profileItem(id), "DELETE", undefined, fetcher),
    listProfileVersions: async (id) =>
      (await request<{ versions: ProfileVersion[] }>(`${profileItem(id)}/versions`, undefined, fetcher)).versions,
    restoreProfileItem: (id, version) => mutate(`${profileItem(id)}/restore`, "POST", { version }, fetcher),
    dismissSkill: (id, dismissed) => mutate(`${profileItem(id)}/dismissed`, "PUT", { dismissed }, fetcher),
    previewProfile: (teamId, blueprint) =>
      request(`/v1/profile-preview?${new URLSearchParams({ teamId, blueprint })}`, undefined, fetcher),
    getProfilePolicy: () => request("/v1/profile-policy", undefined, fetcher),
    setProfilePolicy: (policy) => mutate("/v1/profile-policy", "PUT", policy, fetcher),
    getTeamProfilePolicy: (teamId) => request(`${team(teamId)}/profile-policy`, undefined, fetcher),
    setTeamProfilePolicy: (teamId, policy) => mutate(`${team(teamId)}/profile-policy`, "PUT", policy, fetcher),
    listMcpServers: (level) => request(`${profile(level)}/mcp-servers`, undefined, fetcher),
    createMcpServer: (level, req) => mutate(`${profile(level)}/mcp-servers`, "POST", req, fetcher),
    updateMcpServer: (id, req) => mutate(mcpServer(id), "PUT", req, fetcher),
    deleteMcpServer: (id) => mutate(mcpServer(id), "DELETE", undefined, fetcher),
    testMcpServer: (id) => mutate(`${mcpServer(id)}/test`, "POST", undefined, fetcher),
    approveMcpIssuer: (id, { issuer, host, resource }) =>
      mutate(`${mcpServer(id)}/issuer`, "PUT", { issuer, host, resource }, fetcher),
    connectMcp: (id) => mutate(`${mcpServer(id)}/login`, "POST", undefined, fetcher),
    setMcpLoginTasks: (id, unattended) => mutate(`${mcpServer(id)}/login`, "PATCH", { unattended }, fetcher),
    disconnectMcp: (id) => mutate(`${mcpServer(id)}/login`, "DELETE", undefined, fetcher),
    listMcpLogins: async () => (await request<{ items: OwnMcpLogin[] }>("/v1/mcp-logins", undefined, fetcher)).items,
    getMcpAuthorization: (id) => request(`/v1/mcp-authorizations/${encodeURIComponent(id)}`, undefined, fetcher),
    getSandboxProfile: (sandboxId) => request(`${sbx(sandboxId)}/profile`, undefined, fetcher),
    applySandboxProfile: (sandboxId) => mutate(`${sbx(sandboxId)}/profile`, "POST", undefined, fetcher),
    deleteTrigger: (id) => mutate(`/v1/triggers/${encodeURIComponent(id)}`, "DELETE", undefined, fetcher),
    renameSandbox: (id, title) => mutate(sbx(id), "PATCH", { title }, fetcher),
    keepSandbox: (id, change) => mutate(sbx(id), "PATCH", change, fetcher),
    setSandboxConnection: (id, connectionId) => mutate(sbx(id), "PATCH", { connectionId }, fetcher),
    getWork: (sandboxId) => request(`${sbx(sandboxId)}?_expand=links,activity`, undefined, fetcher),
    getChanges: (sandboxId) => request(`${sbx(sandboxId)}/changes`, undefined, fetcher),
    getFileDiff: (sandboxId, path) =>
      request(`${sbx(sandboxId)}/changes?path=${encodeURIComponent(path)}`, undefined, fetcher),
    listPrints: (sandboxId) => listAll<BrowserPrint>(`${sbx(sandboxId)}/prints`, fetcher),
    printUrl: (print) => `${API_BASE}${printPath(print)}`,
    printThumbUrl: (print) => `${API_BASE}${printPath(print)}/thumbnail`,
    deletePrint: (print) => mutate(printPath(print), "DELETE", undefined, fetcher),
    getTriggerPrintAudience: (id) =>
      request(`/v1/triggers/${encodeURIComponent(id)}/print-audience`, undefined, fetcher),
    getPrintAudience: (req) =>
      request(
        `/v1/print-audience?${new URLSearchParams(Object.entries(req).filter(([, v]) => v) as [string, string][])}`,
        undefined,
        fetcher
      ),
    getPrintTargets: (sandboxId) => request(`${sbx(sandboxId)}/print-targets`, undefined, fetcher),
    publishPrint: (print, req) => mutate(`${printPath(print)}/publish`, "POST", req, fetcher),
    listTasks(cursor) {
      return listPage<Task>("/v1/tasks", cursor, fetcher)
    },
    listQueue: () => listAll<QueueItem>("/v1/queue", fetcher),
    cancelTask: (id) => mutate(`/v1/tasks/${encodeURIComponent(id)}/cancel`, "POST", undefined, fetcher),
    confirmTask: (id) => mutate(`/v1/tasks/${encodeURIComponent(id)}/confirm`, "POST", undefined, fetcher),
    cancelQueue: (id) => mutate(`/v1/triggers/${encodeURIComponent(id)}/queue/cancel`, "POST", undefined, fetcher),
    confirmQueue: (id) => mutate(`/v1/triggers/${encodeURIComponent(id)}/queue/confirm`, "POST", undefined, fetcher),
    createMergeRequest: (sandboxId, req) => mutate(`${sbx(sandboxId)}/merge-requests`, "POST", req, fetcher),
    getSessionRecording: (sandboxId, session) => request(recording(sandboxId, session), undefined, fetcher),
    startRecording: (sandboxId, session) => mutate(recording(sandboxId, session), "POST", undefined, fetcher),
    stopRecording: (sandboxId, session) => mutate(recording(sandboxId, session), "DELETE", undefined, fetcher),
    listRecordings: () => listAll<Recording>("/v1/recordings", fetcher),
    getRecordingContent: async (id) => (await send(`${recordings(id)}/content`, undefined, fetcher)).text(),
    recordingDownloadUrl: ({ id }) => `${API_BASE}${recordings(id)}/download`,
    deleteRecording: (id) => mutate(recordings(id), "DELETE", undefined, fetcher),
    listStoredRecordings: () => listAll<StoredRecording>("/v1/organization/recordings", fetcher),
    getSessionShares: (sandboxId, session) => request(shares(sandboxId, session), undefined, fetcher),
    shareSession: async (sandboxId, session, req) =>
      (await mutate<{ shares: SessionShare[] }>(shares(sandboxId, session), "POST", req, fetcher)).shares,
    setShareAccess: (sandboxId, session, access) =>
      mutate(`${shares(sandboxId, session)}/access`, "PUT", access, fetcher),
    stopSharing: (sandboxId, session) => mutate(shares(sandboxId, session), "DELETE", undefined, fetcher),
    stopShare: (sandboxId, shareId) =>
      mutate(`${sbx(sandboxId)}/shares/${encodeURIComponent(shareId)}`, "DELETE", undefined, fetcher),
    giveControl: (sandboxId, shareId, seconds) => mutate(control(sandboxId, shareId), "POST", { seconds }, fetcher),
    takeControl: (sandboxId, shareId) => mutate(control(sandboxId, shareId), "DELETE", undefined, fetcher),
    returnControl: (shareId) =>
      mutate(`/v1/shared-sessions/${encodeURIComponent(shareId)}/control`, "DELETE", undefined, fetcher),
    listSharedSessions: () => listAll<SharedSession>("/v1/shared-sessions", fetcher),
    getSharedChanges: (shareId) => request(`${sharedSession(shareId)}/changes`, undefined, fetcher),
    getSharedFileDiff: (shareId, path) =>
      request(`${sharedSession(shareId)}/changes?path=${encodeURIComponent(path)}`, undefined, fetcher),
    openSharedPreview: (shareId) => mutate(`${sharedSession(shareId)}/preview`, "POST", undefined, fetcher),
    listSharedAttachments: async (shareId) =>
      (await request<{ attachments: SharedAttachment[] }>(`${sharedSession(shareId)}/attachments`, undefined, fetcher))
        .attachments,
    downloadSharedAttachment: async (shareId, id, signal) => {
      const path = `${sharedSession(shareId)}/attachments/${encodeURIComponent(id)}`
      const res = await send(path, { signal }, fetcher)
      return res.blob().catch(() => {
        throw new ApiError(
          0,
          "interrupted",
          "O download foi interrompido. O dono pode ter deixado de mostrar os anexos."
        )
      })
    },
    getHandoff: (sandboxId) => request(handoff(sandboxId), undefined, fetcher),
    offerHandoff: (sandboxId, req) => mutate(handoff(sandboxId), "POST", req, fetcher),
    cancelHandoff: (sandboxId) => mutate(handoff(sandboxId), "DELETE", undefined, fetcher),
    listSplits: () => listAll<Split>("/v1/splits", fetcher),
    getSplit: (id) => request(split(id), undefined, fetcher),
    splitRoom: (parts, separate) => request(`/v1/splits/room?parts=${parts}&separate=${separate}`, undefined, fetcher),
    createSplit: (req) => mutate("/v1/splits", "POST", req, fetcher),
    confirmSplit: (id, req) => mutate(`${split(id)}/confirm`, "POST", req, fetcher),
    continueSplit: (id) => mutate(`${split(id)}/continue`, "POST", undefined, fetcher),
    cancelSplit: (id) => mutate(`${split(id)}/cancel`, "POST", undefined, fetcher),
    separateSplit: (id) => mutate(`${split(id)}/separate`, "POST", undefined, fetcher),
    deleteSplit: (id) => mutate(split(id), "DELETE", undefined, fetcher),
    movePart: (id, part, action) =>
      mutate(`${split(id)}/parts/${encodeURIComponent(part)}/${action}`, "POST", undefined, fetcher),
    listHandoffs: () => listAll<ReceivedHandoff>("/v1/handoffs", fetcher),
    acceptHandoff: (id, req) => mutate(`${receivedHandoff(id)}/accept`, "POST", req, fetcher),
    refuseHandoff: (id) => mutate(`${receivedHandoff(id)}/refuse`, "POST", undefined, fetcher),
    getSandboxBrief: async (sandboxId) => {
      try {
        return await request<SandboxBrief>(`${sbx(sandboxId)}/brief`, undefined, fetcher)
      } catch (err) {
        if (err instanceof ApiError && err.status === 404) return null
        throw err
      }
    },
    getSandboxPrompt: async (sandboxId) => {
      try {
        return await request<SandboxPrompt>(`${sbx(sandboxId)}/prompt`, undefined, fetcher)
      } catch (err) {
        if (err instanceof ApiError && err.status === 404) return null
        throw err
      }
    },
    suggest: (shareId, text) => mutate(received(shareId), "POST", { text }, fetcher),
    listSuggestions: async (shareId) =>
      (await request<{ suggestions: Suggestion[] }>(received(shareId), undefined, fetcher)).suggestions,
    withdrawSuggestion: (shareId, id) =>
      mutate(`${received(shareId)}/${encodeURIComponent(id)}`, "DELETE", undefined, fetcher),
    acceptSuggestion: (sandboxId, id, req) => mutate(`${suggestion(sandboxId, id)}/accept`, "POST", req, fetcher),
    refuseSuggestion: (sandboxId, id) => mutate(`${suggestion(sandboxId, id)}/refuse`, "POST", undefined, fetcher),
    getSandboxEditors: (sandboxId) => request(`${sbx(sandboxId)}/editor`, undefined, fetcher),
    createEditorCode: (sandboxId) => mutate(`${sbx(sandboxId)}/editor`, "POST", undefined, fetcher),
    endEditor: (sandboxId, id) =>
      mutate(`${sbx(sandboxId)}/editor/${encodeURIComponent(id)}`, "DELETE", undefined, fetcher),
    getWebEditor: (sandboxId) => request(`${sbx(sandboxId)}/web-editor`, undefined, fetcher),
    openWebEditor: (sandboxId) => mutate(`${sbx(sandboxId)}/web-editor`, "POST", undefined, fetcher),
    endWebEditor: (sandboxId) => mutate(`${sbx(sandboxId)}/web-editor`, "DELETE", undefined, fetcher),
    async listEditorDownloads() {
      const res = await fetcher("/downloads/SHA256SUMS")
      if (res.status === 404) return []
      if (!res.ok) throw new ApiError(res.status, "unavailable", "Não foi possível ler a lista de programas.")
      // Um servidor que responde a página da interface a tudo também não tem o programa.
      return [...(await res.text()).matchAll(/^([0-9a-f]{64}) [ *](ra-editor-[a-z0-9-]+)$/gm)].map(
        ([, sha256, name]) => ({ name, sha256 })
      )
    },
    openPreview: (sandboxId, port) => mutate(`${sbx(sandboxId)}/previews`, "POST", { port }, fetcher),
    uploadAttachment(sandboxId, file, session) {
      if (file.size > MAX_UPLOAD_BYTES) {
        return Promise.reject(new ApiError(413, "too_large", "O arquivo passa do limite de 25 MB."))
      }
      const query = new URLSearchParams({ name: file.name || "anexo", session })
      return request<UploadResult>(
        `${sbx(sandboxId)}/uploads?${query}`,
        { method: "POST", body: file, headers: { ...CSRF_HEADER } },
        fetcher
      )
    },
  }
}

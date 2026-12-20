import {
  ApiError,
  type AuditEntry,
  type Blueprint,
  type BlueprintProposal,
  type OrgTheme,
  type PlatformApi,
  type SandboxInfo,
  type Task,
  type Schedule,
  type Trigger,
  type UploadResult,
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
  error?: { code?: string; message?: string }
}

/**
 * Faz a requisição e converte respostas de erro em ApiError.
 * Falhas de rede viram ApiError com código "network".
 */
export async function request<T>(path: string, init?: RequestInit, fetcher: typeof fetch = fetch): Promise<T> {
  let res: Response
  try {
    res = await fetcher(`${API_BASE}${path}`, init)
  } catch {
    throw new ApiError(0, "network", "Não foi possível falar com a plataforma.")
  }
  if (!res.ok) {
    const body = (await res.json().catch(() => ({}))) as ErrorEnvelope
    throw new ApiError(
      res.status,
      body.error?.code ?? "http_error",
      body.error?.message ?? `A plataforma respondeu ${res.status}.`
    )
  }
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

const sbx = (id: string) => `/v1/sandboxes/${encodeURIComponent(id)}`

/** Cria a implementação da API que conversa com o control plane. */
export function createHttpApi(fetcher: typeof fetch = fetch): PlatformApi {
  return {
    me: () => request("/v1/me", undefined, fetcher),
    logout: () => mutate("/auth/logout", "POST", undefined, fetcher),
    getLoginOptions: () => request("/auth/options", undefined, fetcher),
    loginWithPassword: (email, password, newPassword) =>
      mutate("/auth/password", "POST", { email, password, newPassword }, fetcher),
    changePassword: (current, next) => mutate("/v1/me/password", "PUT", { current, new: next }, fetcher),
    getLimits: () => request("/v1/limits", undefined, fetcher),
    setLimits: (limits) => mutate("/v1/limits", "PUT", limits, fetcher),
    resetLimits: () => mutate("/v1/limits", "DELETE", undefined, fetcher),
    getAccess: () => request("/v1/access", undefined, fetcher),
    setLocalLogin: (enabled) => mutate("/v1/access/local", "PUT", { enabled }, fetcher),
    saveLoginProvider: (id, req) =>
      id
        ? mutate(`/v1/access/providers/${encodeURIComponent(id)}`, "PUT", req, fetcher)
        : mutate("/v1/access/providers", "POST", req, fetcher),
    deleteLoginProvider: (id) => mutate(`/v1/access/providers/${encodeURIComponent(id)}`, "DELETE", undefined, fetcher),
    createPerson: (req) => mutate("/v1/access/people", "POST", req, fetcher),
    setPersonAccess: (id, access) => mutate(`/v1/access/people/${encodeURIComponent(id)}`, "PUT", access, fetcher),
    resetPersonPassword: (id) =>
      mutate(`/v1/access/people/${encodeURIComponent(id)}/password`, "POST", undefined, fetcher),
    async listBlueprints() {
      return (await request<{ items: Blueprint[] }>("/v1/blueprints", undefined, fetcher)).items
    },
    async listSandboxes() {
      return (await request<{ items: SandboxInfo[] }>("/v1/sandboxes", undefined, fetcher)).items
    },
    async getProductName() {
      return (await request<{ productName: string }>("/branding", undefined, fetcher)).productName
    },
    async listThemes() {
      return (await request<{ items: OrgTheme[] }>("/v1/themes", undefined, fetcher)).items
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
    async listAudit() {
      return (await request<{ items: AuditEntry[] }>("/v1/audit", undefined, fetcher)).items
    },
    saveBlueprint: (sandboxId, name, description) =>
      mutate(`${sbx(sandboxId)}/blueprint`, "POST", { name, description }, fetcher),
    deleteBlueprint: (id) => mutate(`/v1/blueprints/${encodeURIComponent(id)}`, "DELETE", undefined, fetcher),
    getBlueprint: (id) => request(`/v1/blueprints/${encodeURIComponent(id)}`, undefined, fetcher),
    updateBlueprint: (id, req) => mutate(`/v1/blueprints/${encodeURIComponent(id)}`, "PUT", req, fetcher),
    duplicateBlueprint: (id) =>
      mutate(`/v1/blueprints/${encodeURIComponent(id)}/duplicate`, "POST", undefined, fetcher),
    restoreBlueprint: (id) => mutate(`/v1/blueprints/${encodeURIComponent(id)}/versions`, "DELETE", undefined, fetcher),
    async listProposals() {
      return (await request<{ items: BlueprintProposal[] }>("/v1/blueprint-proposals", undefined, fetcher)).items
    },
    approveProposal: (id) =>
      mutate(`/v1/blueprint-proposals/${encodeURIComponent(id)}/approve`, "POST", undefined, fetcher),
    rejectProposal: (id) => mutate(`/v1/blueprint-proposals/${encodeURIComponent(id)}`, "DELETE", undefined, fetcher),
    createSandbox: (req) => mutate("/v1/sandboxes", "POST", req, fetcher),
    suspendSandbox: (id) => mutate(`${sbx(id)}/suspend`, "POST", undefined, fetcher),
    resumeSandbox: (id) => mutate(`${sbx(id)}/resume`, "POST", undefined, fetcher),
    deleteSandbox: (id) => mutate(sbx(id), "DELETE", undefined, fetcher),
    createSession: (sandboxId, name) => mutate(`${sbx(sandboxId)}/sessions`, "POST", name ? { name } : {}, fetcher),
    killSession: (sandboxId, name) =>
      mutate(`${sbx(sandboxId)}/sessions/${encodeURIComponent(name)}`, "DELETE", undefined, fetcher),
    getGitLab: () => request("/v1/integrations/gitlab", undefined, fetcher),
    connectGitLab: (baseUrl, token) => mutate("/v1/integrations/gitlab", "PUT", { baseUrl, token }, fetcher),
    disconnectGitLab: () => mutate("/v1/integrations/gitlab", "DELETE", undefined, fetcher),
    getGitHub: () => request("/v1/integrations/github", undefined, fetcher),
    connectGitHub: (baseUrl, token) => mutate("/v1/integrations/github", "PUT", { baseUrl, token }, fetcher),
    disconnectGitHub: () => mutate("/v1/integrations/github", "DELETE", undefined, fetcher),
    async listSecrets() {
      const body = await request<{ items: { name: string }[] }>("/v1/secrets", undefined, fetcher)
      return body.items.map((i) => i.name)
    },
    putSecret: (name, value) => mutate(`/v1/secrets/${encodeURIComponent(name)}`, "PUT", { value }, fetcher),
    deleteSecret: (name) => mutate(`/v1/secrets/${encodeURIComponent(name)}`, "DELETE", undefined, fetcher),
    async listSchedules() {
      return (await request<{ items: Schedule[] }>("/v1/schedules", undefined, fetcher)).items
    },
    saveSchedule: (id, req) =>
      id
        ? mutate(`/v1/schedules/${encodeURIComponent(id)}`, "PUT", req, fetcher)
        : mutate("/v1/schedules", "POST", req, fetcher),
    runSchedule: (id) => mutate(`/v1/schedules/${encodeURIComponent(id)}/run`, "POST", undefined, fetcher),
    deleteSchedule: (id) => mutate(`/v1/schedules/${encodeURIComponent(id)}`, "DELETE", undefined, fetcher),
    async listTriggers() {
      return (await request<{ items: Trigger[] }>("/v1/triggers", undefined, fetcher)).items
    },
    createTrigger: (req) => mutate("/v1/triggers", "POST", req, fetcher),
    getTriggerWebhook: (id) => request(`/v1/triggers/${encodeURIComponent(id)}/webhook`, undefined, fetcher),
    setTriggerUsers: (id, users) => mutate(`/v1/triggers/${encodeURIComponent(id)}/users`, "PUT", { users }, fetcher),
    setTriggerListen: (id, listen, mention) =>
      mutate(`/v1/triggers/${encodeURIComponent(id)}/listen`, "PUT", { listen, mention }, fetcher),
    setTriggerInstructions: (id, instructions) =>
      mutate(`/v1/triggers/${encodeURIComponent(id)}/instructions`, "PUT", { instructions }, fetcher),
    listMemories: () => request("/v1/memories", undefined, fetcher),
    setMemoryEnabled: (enabled) => mutate("/v1/memories/enabled", "PUT", { enabled }, fetcher),
    getMemory: (id) => request(`/v1/memories/${encodeURIComponent(id)}`, undefined, fetcher),
    createMemory: (req) => mutate("/v1/memories", "POST", req, fetcher),
    updateMemory: (id, req) => mutate(`/v1/memories/${encodeURIComponent(id)}`, "PUT", req, fetcher),
    deleteMemory: (id) => mutate(`/v1/memories/${encodeURIComponent(id)}`, "DELETE", undefined, fetcher),
    deleteTrigger: (id) => mutate(`/v1/triggers/${encodeURIComponent(id)}`, "DELETE", undefined, fetcher),
    renameSandbox: (id, title) => mutate(`${sbx(id)}/title`, "PUT", { title }, fetcher),
    getWork: (sandboxId) => request(`${sbx(sandboxId)}/work`, undefined, fetcher),
    async listTasks() {
      return (await request<{ items: Task[] }>("/v1/tasks", undefined, fetcher)).items
    },
    createMergeRequest: (sandboxId, req) => mutate(`${sbx(sandboxId)}/merge-requests`, "POST", req, fetcher),
    uploadAttachment(sandboxId, file) {
      if (file.size > MAX_UPLOAD_BYTES) {
        return Promise.reject(new ApiError(413, "too_large", "O arquivo passa do limite de 25 MB."))
      }
      const query = new URLSearchParams({ name: file.name || "anexo" })
      return request<UploadResult>(
        `${sbx(sandboxId)}/uploads?${query}`,
        { method: "POST", body: file, headers: { ...CSRF_HEADER } },
        fetcher
      )
    },
  }
}

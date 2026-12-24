import {
  ApiError,
  type McpLogin,
  type McpServer,
  type McpServerRequest,
  type McpTool,
  type PlatformApi,
  type ProfilePolicy,
} from "./types"

type McpApi = Pick<
  PlatformApi,
  | "listMcpServers"
  | "createMcpServer"
  | "updateMcpServer"
  | "deleteMcpServer"
  | "testMcpServer"
  | "approveMcpIssuer"
  | "connectMcp"
  | "setMcpLoginTasks"
  | "disconnectMcp"
  | "listMcpLogins"
  | "getMcpAuthorization"
>

const RANK = { organization: 0, team: 1, person: 2 }

const TOOLS: Record<string, string> = {
  buscar: "Busca páginas da documentação por palavras.",
  ler_pagina: "Lê uma página inteira, em Markdown.",
  comentar: "Escreve um comentário numa página, com a conta da credencial.",
}

const NOT_CONNECTED: McpLogin = { state: "none", scopes: [], wanted: [], unattended: false }
const ISSUER = "https://login.example.com"
/** Cada servidor tem o seu endereço de retorno. */
const CALLBACK = "https://agentes.example.com/api/auth/mcp"
const SCOPES = ["tarefas:ler", "tarefas:escrever"]

/** Os servidores MCP da demonstração. Nada sai do navegador: o teste responde com dados de exemplo. */
export function demoMcpServers(now: () => number, policy: () => Promise<ProfilePolicy>): McpApi {
  let counter = 0
  const servers = new Map<string, { level: string; server: McpServer }>()
  const logins = new Map<string, McpLogin>()
  const put = (level: string, id: string, given: McpServerRequest, old?: McpServer) => {
    const req = { ...given }
    delete req.clientSecret // o segredo não volta
    const at = new Date(now()).toISOString()
    const same = old?.url === req.url && old.auth === req.auth && old.clientId === req.clientId
    if (!same) logins.delete(id)
    const server: McpServer = {
      id,
      level: level === "me" ? "person" : level === "organization" ? "organization" : "team",
      ...(level !== "me" && level !== "organization" ? { teamId: level } : {}),
      ...structuredClone(req),
      headers: req.headers.map((h) => h.name),
      ready: true,
      version: (old?.version ?? 0) + 1,
      changed: old?.url === req.url ? old.changed : [],
      issuer: same ? old.issuer : undefined,
      loginHost: same ? old.loginHost : undefined,
      hasSecret: !!req.clientId && (!!given.clientSecret || (same && old.hasSecret)),
      savedBy: "Dev Demonstração",
      createdAt: old?.createdAt ?? at,
      updatedAt: at,
    }
    servers.set(id, { level, server })
    return server
  }
  const example = {
    auth: "headers" as const,
    scopes: [],
    headers: [{ name: "Authorization" }],
    tools: [],
    enabled: true,
    unattended: false,
  }
  put("organization", "mcp-docs", {
    ...example,
    name: "documentacao",
    description: "Busca na documentação da Acme. Use antes de propor uma integração.",
    url: "https://docs.example.com/mcp",
    unattended: true,
  }).changed = ["comentar"]
  put("team-pagamentos", "mcp-erros", {
    ...example,
    name: "erros",
    description: "Consulta os erros das aplicações do time.",
    url: "https://erros.interno.example.com/mcp",
    tools: ["buscar"],
  })
  put("organization", "mcp-tarefas", {
    ...example,
    name: "tarefas",
    description: "Lê e muda as tarefas da Acme, com a conta de cada pessoa.",
    url: "https://tarefas.example.com/mcp",
    auth: "oauth",
    headers: [],
    unattended: true,
  }).issuer = ISSUER
  servers.get("mcp-tarefas")!.server.loginHost = "login.example.com"
  logins.set("mcp-tarefas", {
    ...NOT_CONNECTED,
    state: "connected",
    scopes: SCOPES,
    since: new Date(now()).toISOString(),
  })
  const blockedBy = (s: McpServer, accepts: boolean): McpServer["blocked"] => {
    if (s.auth === "oauth" && !accepts) return "logins"
    if (s.url.includes("interno")) return "network"
    return s.auth === "oauth" && !s.issuer ? "issuer" : undefined
  }
  const loginOf = (id: string) => structuredClone(logins.get(id) ?? NOT_CONNECTED)
  const connected = (id: string) => {
    const login = logins.get(id)
    if (!login) throw new ApiError(404, "not_found", "Você não está conectado a este servidor.")
    return login
  }
  const find = (id: string) => {
    const found = servers.get(id)
    if (!found) throw new ApiError(404, "not_found", "Esse servidor não existe.")
    return found
  }
  const unique = (level: string, name: string, id = "") => {
    if ([...servers.values()].some((s) => s.level === level && s.server.name === name && s.server.id !== id))
      throw new ApiError(409, "conflict", `Este perfil já tem um servidor chamado ${name}.`)
  }
  return {
    async listMcpServers(level) {
      const { maxMcpServers, personalMcp, mcpLogins } = await policy()
      const items = [...servers.values()].filter((s) => s.level === level).map((s) => structuredClone(s.server))
      const above = (s: McpServer) =>
        [...servers.values()].find(
          (o) => o.server.enabled && o.server.name === s.name && RANK[o.server.level] < RANK[s.level]
        )
      for (const s of items) {
        s.blocked = blockedBy(s, mcpLogins)
        if (s.auth === "oauth") Object.assign(s, { login: loginOf(s.id), callbackUrl: `${CALLBACK}/${s.id}` })
        const over = above(s)
        if (over) s.blocked ??= over.level === "organization" ? "name" : "team"
      }
      return {
        items: items.sort((a, b) => a.name.localeCompare(b.name)),
        canEdit: true,
        canDelete: true,
        limit: maxMcpServers,
        allowed: level !== "me" || personalMcp,
        logins: mcpLogins,
      }
    },
    async createMcpServer(level, req) {
      unique(level, req.name)
      counter += 1
      return structuredClone(put(level, `mcp-demo${counter}`, req))
    },
    async updateMcpServer(id, req) {
      const { level, server } = find(id)
      if (req.version !== server.version)
        throw new ApiError(
          409,
          "conflict",
          "Alguém mudou este servidor enquanto isso; veja como ele está e mude de novo."
        )
      unique(level, req.name, id)
      return structuredClone(put(level, id, req, server))
    },
    async deleteMcpServer(id) {
      servers.delete(find(id).server.id)
      logins.delete(id)
    },
    async testMcpServer(id) {
      const { server } = find(id)
      if (blockedBy(server, true) === "network") return { tools: [], reason: "network" }
      const login = server.auth === "oauth" && {
        issuer: ISSUER,
        host: "login.example.com",
        scopes: server.scopes.length > 0 ? server.scopes : SCOPES,
        client: server.clientId ? ("given" as const) : ("automatic" as const),
        callbackUrl: `${CALLBACK}/${id}`,
        approved: server.issuer === ISSUER,
      }
      if (login && logins.get(id)?.state !== "connected") return { tools: [], login }
      const tools = Object.entries(TOOLS).map(([name, description]): McpTool => ({
        name,
        description,
        allowed: server.tools.length === 0 || server.tools.includes(name),
        changed: server.changed.includes(name),
      }))
      server.changed = []
      return { tools, ...(login && { login }) }
    },
    async approveMcpIssuer(id, { issuer, host }) {
      const { server } = find(id)
      Object.assign(server, { issuer, loginHost: host, version: server.version + 1 })
      return structuredClone(server)
    },
    async connectMcp(id) {
      const { server } = find(id)
      return {
        url: `?${new URLSearchParams({ mcp_login: id })}`,
        host: "login.example.com",
        issuer: server.issuer ?? ISSUER,
        scopes: server.scopes.length > 0 ? server.scopes : SCOPES,
      }
    },
    async setMcpLoginTasks(id, unattended) {
      return structuredClone(Object.assign(connected(id), { unattended }))
    },
    async disconnectMcp(id) {
      connected(id)
      logins.delete(id)
      return { revocation: "revoked", issuer: ISSUER }
    },
    async listMcpLogins() {
      return [...logins].map(([id, login]) => {
        const { server } = find(id)
        const { name, level, teamId, url, issuer = "" } = server
        return {
          ...structuredClone(login),
          serverId: id,
          server: name,
          level,
          teamId,
          url,
          issuer,
          idle: !server.enabled,
        }
      })
    },
    async getMcpAuthorization(id) {
      const { server } = find(id)
      const scopes = server.scopes.length > 0 ? server.scopes : SCOPES
      logins.set(id, { ...NOT_CONNECTED, state: "connected", scopes, since: new Date(now()).toISOString() })
      return { state: "connected", server: server.name, level: server.level, teamId: server.teamId }
    },
  }
}

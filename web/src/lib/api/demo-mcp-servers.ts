import {
  ApiError,
  type McpServer,
  type McpServerRequest,
  type McpTool,
  type PlatformApi,
  type ProfilePolicy,
} from "./types"

type McpApi = Pick<
  PlatformApi,
  "listMcpServers" | "createMcpServer" | "updateMcpServer" | "deleteMcpServer" | "testMcpServer"
>

const RANK = { organization: 0, team: 1, person: 2 }

const TOOLS: Record<string, string> = {
  buscar: "Busca páginas da documentação por palavras.",
  ler_pagina: "Lê uma página inteira, em Markdown.",
  comentar: "Escreve um comentário numa página, com a conta da credencial.",
}

/** Os servidores MCP da demonstração. Nada sai do navegador: o teste responde com dados de exemplo. */
export function demoMcpServers(now: () => number, policy: () => Promise<ProfilePolicy>): McpApi {
  let counter = 0
  const servers = new Map<string, { level: string; server: McpServer }>()
  const put = (level: string, id: string, req: McpServerRequest, old?: McpServer) => {
    const at = new Date(now()).toISOString()
    const server: McpServer = {
      id,
      level: level === "me" ? "person" : level === "organization" ? "organization" : "team",
      ...(level !== "me" && level !== "organization" ? { teamId: level } : {}),
      ...structuredClone(req),
      headers: req.headers.map((h) => h.name),
      ready: true,
      version: (old?.version ?? 0) + 1,
      changed: old?.url === req.url ? old.changed : [],
      savedBy: "Dev Demonstração",
      createdAt: old?.createdAt ?? at,
      updatedAt: at,
    }
    server.blocked = server.url.includes("interno") ? "network" : undefined
    servers.set(id, { level, server })
    return server
  }
  const example = {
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
      const { maxMcpServers, personalMcp } = await policy()
      const items = [...servers.values()].filter((s) => s.level === level).map((s) => structuredClone(s.server))
      const above = (s: McpServer) =>
        [...servers.values()].find(
          (o) => o.server.enabled && o.server.name === s.name && RANK[o.server.level] < RANK[s.level]
        )
      for (const s of items) {
        const over = above(s)
        if (over) s.blocked ??= over.level === "organization" ? "name" : "team"
      }
      return {
        items: items.sort((a, b) => a.name.localeCompare(b.name)),
        canEdit: true,
        canDelete: true,
        limit: maxMcpServers,
        allowed: level !== "me" || personalMcp,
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
    },
    async testMcpServer(id) {
      const { server } = find(id)
      if (server.blocked) return { tools: [], reason: "network" }
      const tools = Object.entries(TOOLS).map(([name, description]): McpTool => ({
        name,
        description,
        allowed: server.tools.length === 0 || server.tools.includes(name),
        changed: server.changed.includes(name),
      }))
      server.changed = []
      return { tools }
    },
  }
}

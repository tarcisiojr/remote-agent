import { describe, expect, it, vi } from "vitest"

import { ALL_REPOS } from "../repo-rule"
import { createHttpApi, MAX_UPLOAD_BYTES, request } from "./http-api"
import { ApiError, type BrowserPrint } from "./types"

function jsonResponse(status: number, body?: unknown): Response {
  return new Response(body === undefined ? null : JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  })
}

/** Corpo de uma lista no padrão da API. */
function list(results: unknown[], nextCursor: string | null = null) {
  return { results, meta: { page: { nextCursor } } }
}

describe("request", () => {
  it("devolve o JSON em caso de sucesso e undefined em 204", async () => {
    const fetcher = vi
      .fn()
      .mockResolvedValueOnce(jsonResponse(200, { ok: 1 }))
      .mockResolvedValueOnce(jsonResponse(204))
    await expect(request("/x", undefined, fetcher)).resolves.toEqual({ ok: 1 })
    await expect(request("/y", undefined, fetcher)).resolves.toBeUndefined()
    expect(fetcher).toHaveBeenCalledWith("/api/x", undefined)
  })

  it("converte o envelope de erro em ApiError", async () => {
    const fetcher = vi
      .fn()
      .mockResolvedValue(jsonResponse(409, { error: { code: "session_exists", message: "já existe" } }))
    const err = await request("/x", undefined, fetcher).catch((e: unknown) => e)
    expect(err).toBeInstanceOf(ApiError)
    expect(err).toMatchObject({ status: 409, code: "session_exists", message: "já existe" })
  })

  it("usa mensagem genérica quando o corpo de erro não é JSON", async () => {
    const fetcher = vi.fn().mockResolvedValue(new Response("falhou", { status: 502 }))
    await expect(request("/x", undefined, fetcher)).rejects.toMatchObject({ code: "http_error", status: 502 })
  })

  it("trata falha de rede", async () => {
    const fetcher = vi.fn().mockRejectedValue(new TypeError("Failed to fetch"))
    await expect(request("/x", undefined, fetcher)).rejects.toMatchObject({ code: "network", status: 0 })
  })
})

describe("createHttpApi", () => {
  it("lista sandboxes", async () => {
    const fetcher = vi.fn().mockResolvedValue(jsonResponse(200, list([{ id: "sbx-api" }])))
    await expect(createHttpApi(fetcher).listSandboxes()).resolves.toEqual([{ id: "sbx-api" }])
  })

  it("segue os cursores até o fim da lista", async () => {
    const fetcher = vi
      .fn()
      .mockResolvedValueOnce(jsonResponse(200, list([{ id: "sbx-a" }], "c1")))
      .mockResolvedValueOnce(jsonResponse(200, list([{ id: "sbx-b" }])))
    await expect(createHttpApi(fetcher).listSandboxes()).resolves.toEqual([{ id: "sbx-a" }, { id: "sbx-b" }])
    expect(fetcher.mock.calls.map((c) => c[0])).toEqual([
      "/api/v1/sandboxes?_limit=200",
      "/api/v1/sandboxes?_limit=200&_cursor=c1",
    ])
  })

  it("mostra o número do pedido quando a plataforma falha", async () => {
    const error = { code: "internal", message: "erro interno", requestId: "8d56" }
    const fetcher = vi.fn().mockResolvedValue(jsonResponse(500, { error }))
    await expect(createHttpApi(fetcher).me()).rejects.toThrow("erro interno (pedido 8d56)")
  })

  it("leva as sandboxes ligadas na recusa pelo limite", async () => {
    const sandboxes = [{ id: "sbx-1", title: "Login" }]
    const error = { code: "running_limit", message: "limite de 1", sandboxes }
    const api = createHttpApi(vi.fn().mockResolvedValue(jsonResponse(409, { error })))
    await expect(api.resumeSandbox("sbx-2")).rejects.toMatchObject({ code: "running_limit", sandboxes })
  })

  it("cria sessão com e sem nome", async () => {
    const fetcher = vi.fn().mockImplementation(async () => jsonResponse(201, { name: "s1" }))
    const api = createHttpApi(fetcher)
    await api.createSession("sbx-api", "fix-auth")
    await api.createSession("sbx-api")
    await api.createSession("sbx-api", undefined, "opencode")
    expect(fetcher.mock.calls[0][0]).toBe("/api/v1/sandboxes/sbx-api/sessions")
    expect(fetcher.mock.calls[0][1].body).toBe('{"name":"fix-auth"}')
    expect(fetcher.mock.calls[1][1].body).toBe("{}")
    expect(fetcher.mock.calls[2][1].body).toBe('{"agent":"opencode"}')
  })

  it("lê e salva os agentes homologados", async () => {
    const fetcher = vi.fn().mockImplementation(async () => jsonResponse(200, { items: [{ id: "claude" }] }))
    const api = createHttpApi(fetcher)
    await expect(api.listAgents()).resolves.toEqual([{ id: "claude" }])
    fetcher.mockImplementation(async () => jsonResponse(204))
    await api.setAgents({ enabled: ["claude"], default: "claude" })
    await api.resetAgents()
    await api.createAgent({} as never)
    await api.updateAgent("a b", {} as never)
    await api.deleteAgent("acme")
    expect(fetcher.mock.calls.map((c) => [c[0], c[1]?.method ?? "GET"])).toEqual([
      ["/api/v1/agents", "GET"],
      ["/api/v1/agents", "PUT"],
      ["/api/v1/agents", "DELETE"],
      ["/api/v1/agents/custom", "POST"],
      ["/api/v1/agents/custom/a%20b", "PUT"],
      ["/api/v1/agents/custom/acme", "DELETE"],
    ])
  })

  it("encerra sessão com DELETE", async () => {
    const fetcher = vi.fn().mockResolvedValue(jsonResponse(204))
    await createHttpApi(fetcher).killSession("sbx-api", "fix-auth")
    expect(fetcher).toHaveBeenCalledWith("/api/v1/sandboxes/sbx-api/sessions/fix-auth", {
      method: "DELETE",
      headers: { "X-Requested-With": "remote-agents" },
    })
  })

  it("envia anexo com o nome na query e recusa arquivos grandes", async () => {
    const fetcher = vi.fn().mockImplementation(async () => jsonResponse(201, { path: "/anexos/a.png" }))
    const api = createHttpApi(fetcher)
    const file = new File(["x"], "a b.png")
    await expect(api.uploadAttachment("sbx-api", file, "fix")).resolves.toEqual({ path: "/anexos/a.png" })
    expect(fetcher.mock.calls[0][0]).toBe("/api/v1/sandboxes/sbx-api/uploads?name=a+b.png&session=fix")

    const big = new File(["x"], "big.bin")
    Object.defineProperty(big, "size", { value: MAX_UPLOAD_BYTES + 1 })
    await expect(api.uploadAttachment("sbx-api", big, "fix")).rejects.toMatchObject({ code: "too_large" })

    const unnamed = new File(["x"], "")
    await api.uploadAttachment("sbx-api", unnamed, "fix")
    expect(fetcher.mock.calls[1][0]).toContain("name=anexo")
  })
})

describe("operações do control plane", () => {
  it("consulta usuário, blueprints e encerra a sessão de login", async () => {
    const fetcher = vi.fn().mockImplementation(async (url: string) => {
      if (url.endsWith("/v1/me")) return jsonResponse(200, { id: "u1", name: "Ana" })
      if (url.includes("/v1/blueprints")) return jsonResponse(200, list([{ id: "linux-claude" }]))
      return jsonResponse(200, { logoutUrl: "" })
    })
    const api = createHttpApi(fetcher)
    await expect(api.me()).resolves.toMatchObject({ name: "Ana" })
    await expect(api.listBlueprints()).resolves.toEqual([{ id: "linux-claude" }])
    await expect(api.logout()).resolves.toEqual({ logoutUrl: "" })
    expect(fetcher.mock.calls[2][1]).toMatchObject({ method: "POST", headers: { "X-Requested-With": "remote-agents" } })
  })

  it("cria, suspende, retoma e apaga sandboxes", async () => {
    const fetcher = vi
      .fn()
      .mockImplementation(async (_url: string, init?: RequestInit) =>
        init?.method === "DELETE" ? new Response(null, { status: 202 }) : jsonResponse(202, { id: "sbx-1" })
      )
    const api = createHttpApi(fetcher)
    await api.createSandbox({ blueprint: "linux-claude", repoUrl: "https://gitlab.com/a/b" })
    await api.suspendSandbox("sbx-1")
    await api.resumeSandbox("sbx-1")
    await expect(api.deleteSandbox("sbx-1")).resolves.toBeUndefined()
    const urls = fetcher.mock.calls.map((c) => `${c[1].method} ${c[0]}`)
    expect(urls).toEqual([
      "POST /api/v1/sandboxes",
      "POST /api/v1/sandboxes/sbx-1/suspend",
      "POST /api/v1/sandboxes/sbx-1/resume",
      "DELETE /api/v1/sandboxes/sbx-1",
    ])
    expect(fetcher.mock.calls[0][1].headers["Content-Type"]).toBe("application/json")
  })

  it("identifica respostas que pedem login", async () => {
    const { isUnauthenticated } = await import("./types")
    const fetcher = vi
      .fn()
      .mockResolvedValue(jsonResponse(401, { error: { code: "unauthenticated", message: "faça login" } }))
    const err = await createHttpApi(fetcher)
      .me()
      .catch((e: unknown) => e)
    expect(isUnauthenticated(err)).toBe(true)
    expect(isUnauthenticated(new Error("x"))).toBe(false)
  })
})

describe("temas e auditoria", () => {
  it("instala, ativa, volta ao padrão, apaga e lista", async () => {
    const fetcher = vi
      .fn()
      .mockResolvedValueOnce(jsonResponse(200, { productName: "ACME" }))
      .mockResolvedValueOnce(jsonResponse(200, list([])))
      .mockResolvedValueOnce(jsonResponse(201, { theme: { id: "thm-1" }, ignored: ["font-sans"] }))
      .mockImplementation(async (path: string) =>
        path.endsWith("/audit") ? jsonResponse(200, list([{ id: 1 }])) : new Response(null, { status: 204 })
      )
    const api = createHttpApi(fetcher)
    await expect(api.getProductName()).resolves.toBe("ACME")
    await expect(api.listThemes()).resolves.toEqual([])
    await expect(api.installTheme('{"name":"acme"}')).resolves.toMatchObject({ ignored: ["font-sans"] })
    await api.activateTheme("thm-1")
    await api.activateTheme(null)
    await api.deleteTheme("thm-1")
    await expect(api.listAudit()).resolves.toEqual({ items: [{ id: 1 }], nextCursor: null })
    expect(fetcher.mock.calls[2][1].body).toBe('{"name":"acme"}')
    expect(fetcher.mock.calls.slice(3, 5).map((c) => c[1].body)).toEqual(['{"id":"thm-1"}', '{"id":""}'])
    expect(api.themeCssUrl(null)).toBe("/api/theme.css")
    expect(api.themeCssUrl("thm-1")).toBe("/api/v1/themes/thm-1/theme.css")
  })
})

describe("blueprints salvos", () => {
  it("salva a partir de uma sandbox e apaga", async () => {
    const fetcher = vi
      .fn()
      .mockResolvedValueOnce(jsonResponse(201, { id: "snap-1" }))
      .mockResolvedValueOnce(new Response(null, { status: 204 }))
    const api = createHttpApi(fetcher)
    await expect(api.saveBlueprint("sbx-1", { name: "API", description: "com deps" })).resolves.toEqual({
      id: "snap-1",
    })
    await expect(api.deleteBlueprint("snap-1")).resolves.toBeUndefined()
    expect(fetcher.mock.calls.map((c) => `${c[1].method} ${c[0]}`)).toEqual([
      "POST /api/v1/sandboxes/sbx-1/blueprints",
      "DELETE /api/v1/blueprints/snap-1",
    ])
    expect(JSON.parse(fetcher.mock.calls[0][1].body)).toEqual({ name: "API", description: "com deps" })
  })
})

describe("edição de blueprints", () => {
  it("lê, salva, duplica e restaura", async () => {
    const fetcher = vi.fn<(url: string, init?: RequestInit) => Promise<Response>>(async () => jsonResponse(200, {}))
    const api = createHttpApi(fetcher as unknown as typeof fetch)
    const req = { devcontainer: "{}", dockerfile: "", baseVersion: 2 }
    await api.getBlueprint("a")
    await api.updateBlueprint("a", req)
    await api.duplicateBlueprint("a")
    await api.restoreBlueprint("a")
    expect(fetcher.mock.calls.map((c) => `${c[1]?.method ?? "GET"} ${c[0]}`)).toEqual([
      "GET /api/v1/blueprints/a",
      "PUT /api/v1/blueprints/a",
      "POST /api/v1/blueprints/a/duplicate",
      "DELETE /api/v1/blueprints/a/versions",
    ])
    expect(JSON.parse(fetcher.mock.calls[1][1]?.body as string)).toEqual(req)
  })

  it("lê, muda e roda a manutenção", async () => {
    const list = { results: [], meta: { page: {} } }
    const fetcher = vi.fn<(url: string, init?: RequestInit) => Promise<Response>>(async (url) =>
      jsonResponse(200, url.includes("/runs?") ? list : {})
    )
    const api = createHttpApi(fetcher as unknown as typeof fetch)
    await api.getUpkeep("a")
    const req = {
      test: true,
      refresh: true,
      cron: "0 3 * * 0",
      timeZone: "UTC",
      onFix: true,
      workspace: false,
      repoUrl: "",
      branch: "",
    }
    await api.setUpkeep("a", req)
    await api.getSavedWorkspace("a")
    await api.listRuns("a")
    await api.getRun("a", "run/1")
    await api.startRun("a", "test")
    await api.cancelRun("a", "run/1")
    expect(fetcher.mock.calls.map((c) => `${c[1]?.method ?? "GET"} ${String(c[0]).split("?")[0]}`)).toEqual([
      "GET /api/v1/blueprints/a/upkeep",
      "PUT /api/v1/blueprints/a/upkeep",
      "GET /api/v1/blueprints/a/workspace",
      "GET /api/v1/blueprints/a/runs",
      "GET /api/v1/blueprints/a/runs/run%2F1",
      "POST /api/v1/blueprints/a/runs",
      "DELETE /api/v1/blueprints/a/runs/run%2F1",
    ])
    expect(JSON.parse(fetcher.mock.calls[1][1]?.body as string)).toEqual(req)
    expect(JSON.parse(fetcher.mock.calls[5][1]?.body as string)).toEqual({ kind: "test" })
  })
})

describe("segurança das imagens", () => {
  it("lê as falhas, verifica, aceita, encerra e troca a chave", async () => {
    const fetcher = vi.fn<(url: string, init?: RequestInit) => Promise<Response>>(async (url, init) => {
      if (init?.method === "DELETE") return new Response(null, { status: 204 })
      return jsonResponse(200, /findings|exceptions\?/.test(url) ? list([{ id: "x" }]) : {})
    })
    const api = createHttpApi(fetcher as unknown as typeof fetch)
    await expect(api.listImageFindings("a/b", 2)).resolves.toEqual([{ id: "x" }])
    await api.scanBlueprint("a", 2)
    await expect(api.listImageExceptions()).resolves.toEqual([{ id: "x" }])
    await api.createImageException({ scope: "blueprint", targetId: "a", kind: "unverified", reason: "motivo", days: 3 })
    await api.revokeImageException("exc-1")
    await api.getImageSecurity()
    await api.rotateSigningKey(true)
    expect(fetcher.mock.calls.map((c) => `${c[1]?.method ?? "GET"} ${c[0]}`)).toEqual([
      "GET /api/v1/blueprints/a%2Fb/versions/2/findings?_limit=200",
      "POST /api/v1/blueprints/a/versions/2/scan",
      "GET /api/v1/image-exceptions?_limit=200",
      "POST /api/v1/image-exceptions",
      "DELETE /api/v1/image-exceptions/exc-1",
      "GET /api/v1/image-security",
      "POST /api/v1/image-security/signing-key/rotate",
    ])
    expect(fetcher.mock.calls[6][1]?.body).toBe('{"leaked":true}')
  })
})

describe("limpeza das imagens", () => {
  it("lê, configura, apaga uma e pede o disco de volta", async () => {
    const fetcher = vi.fn<(url: string, init?: RequestInit) => Promise<Response>>(async (_, init) =>
      init?.method === "DELETE" || init?.method === "POST" ? new Response(null, { status: 204 }) : jsonResponse(200, {})
    )
    const api = createHttpApi(fetcher as unknown as typeof fetch)
    await api.getImageCleanup()
    await api.setImageCleanup({ mode: "report", compactHour: 3, timeZone: "UTC" })
    await api.deleteImageLeftover("10.0.0.1:5000/remote-agents/blueprint-a:1")
    await api.compactRegistry()
    expect(fetcher.mock.calls.map((c) => `${c[1]?.method ?? "GET"} ${c[0]}`)).toEqual([
      "GET /api/v1/image-cleanup",
      "PUT /api/v1/image-cleanup",
      "DELETE /api/v1/image-cleanup/leftovers?ref=10.0.0.1%3A5000%2Fremote-agents%2Fblueprint-a%3A1",
      "POST /api/v1/image-cleanup/compact",
    ])
    expect(fetcher.mock.calls[1][1]?.body).toBe('{"mode":"report","compactHour":3,"timeZone":"UTC"}')
  })
})

describe("propostas do agente", () => {
  it("lista, aprova e recusa", async () => {
    const fetcher = vi
      .fn()
      .mockResolvedValueOnce(jsonResponse(200, list([{ id: "prp-1" }])))
      .mockResolvedValueOnce(jsonResponse(201, { id: "snap-1" }))
      .mockResolvedValueOnce(new Response(null, { status: 204 }))
    const api = createHttpApi(fetcher)
    await expect(api.listProposals()).resolves.toEqual([{ id: "prp-1" }])
    await expect(api.approveProposal("prp-1", "https://git.example.com/a?b")).resolves.toEqual({ id: "snap-1" })
    await expect(api.rejectProposal("prp-1")).resolves.toBeUndefined()
    expect(fetcher.mock.calls.map((c) => c[0])).toEqual([
      "/api/v1/blueprint-proposals?_limit=200",
      "/api/v1/blueprint-proposals/prp-1/approve?testRepo=https%3A%2F%2Fgit.example.com%2Fa%3Fb",
      "/api/v1/blueprint-proposals/prp-1",
    ])
  })
})

describe("contas de código pela aplicação do servidor", () => {
  it("chama as rotas da autorização e das aplicações", async () => {
    const fetcher = vi
      .fn()
      .mockImplementation(async (_url: string, init?: RequestInit) =>
        init?.method === "DELETE" ? new Response(null, { status: 204 }) : jsonResponse(200, { ok: true })
      )
    const api = createHttpApi(fetcher)
    await api.startAuthorization({ connectionId: "con-1" })
    await api.getAuthorization("aut/1")
    await api.confirmAuthorization("aut-1")
    await api.cancelAuthorization("aut-1")
    await api.listCodeApps()
    await api.createCodeApp({ provider: "gitlab", clientId: "id", clientSecret: "s" })
    await api.updateCodeApp("app-1", { clientSecret: "s" })
    await api.deleteCodeApp("app-1")
    expect(fetcher.mock.calls.map((c) => `${c[1]?.method ?? "GET"} ${c[0]}`)).toEqual([
      "POST /api/v1/connection-authorizations",
      "GET /api/v1/connection-authorizations/aut%2F1",
      "POST /api/v1/connection-authorizations/aut-1/confirm",
      "DELETE /api/v1/connection-authorizations/aut-1",
      "GET /api/v1/code-apps",
      "POST /api/v1/code-apps",
      "PATCH /api/v1/code-apps/app-1",
      "DELETE /api/v1/code-apps/app-1",
    ])
  })
})

describe("integrações, segredos e automação", () => {
  it("chama as rotas certas com o cabeçalho anti-CSRF nas mutações", async () => {
    const fetcher = vi.fn().mockImplementation(async (url: string, init?: RequestInit) => {
      if (init?.method === "DELETE" || (init?.method === "PUT" && url.includes("/secrets/"))) {
        return new Response(null, { status: 204 })
      }
      if (url.includes("/v1/connections?")) return jsonResponse(200, list([{ id: "con-1" }]))
      if (url.endsWith("/connections/servers")) return jsonResponse(200, { items: [{ provider: "gitlab" }] })
      if (url.endsWith("/chat/channels")) return jsonResponse(200, { items: [{ service: "slack" }] })
      if (url.includes("/v1/secrets?")) return jsonResponse(200, list([{ name: "A" }, { name: "B" }]))
      if (url.includes("/v1/triggers?")) return jsonResponse(200, list([{ id: "trg-1" }]))
      if (url.includes("/v1/tasks?")) return jsonResponse(200, list([{ id: "tsk-1" }]))
      if (url.includes("/v1/memories?") || url.includes("/v1/queue?")) return jsonResponse(200, list([]))
      return jsonResponse(200, { ok: true })
    })
    const api = createHttpApi(fetcher)
    await expect(api.listConnections()).resolves.toEqual([{ id: "con-1" }])
    await expect(api.getConnectionOptions()).resolves.toEqual({ items: [{ provider: "gitlab" }] })
    await api.createConnection({ provider: "gitlab", token: "glpat", repositories: ALL_REPOS })
    await api.updateConnection("con-1", { name: "Trabalho" })
    await api.getConnectionPermissions("con-1")
    await api.getConnectionUsage("con-1")
    await api.matchConnection("https://gitlab.com/a/b")
    await api.matchConnection("https://gitlab.com/a/b", { teamId: "t1", connectionId: "con-1" })
    await api.searchRepositories("con-1", { term: "a b", page: 2 })
    await api.getConnectionImpact("con-1", ALL_REPOS)
    await api.deleteConnection("con-1")
    await api.setSandboxConnection("sbx-1", "con-1")
    await api.getNotifications()
    await api.connectGoogleChat("https://chat.googleapis.com/v1/spaces/A/messages")
    await api.disconnectGoogleChat()
    await expect(api.listChatChannels()).resolves.toEqual([{ service: "slack" }])
    await api.setChatChannel("slack", { enabled: true })
    await api.testChatChannel("slack")
    await api.deleteChatChannel("slack")
    await api.listChatAccounts()
    await api.createChatCode("google-chat")
    await api.unlinkChatAccount("google-chat")
    await expect(api.listSecrets()).resolves.toEqual(["A", "B"])
    await api.putSecret("NPM_TOKEN", "x")
    await api.deleteSecret("NPM_TOKEN")
    await expect(api.listTriggers()).resolves.toEqual([{ id: "trg-1" }])
    await api.createTrigger({ repoUrl: "https://gitlab.com/a/b", blueprint: "linux-claude" })
    await api.getTriggerWebhook("trg-1")
    await api.updateTrigger("trg-1", { instructions: "x" })
    await api.listMemories()
    await api.setMemoryEnabled(true)
    await api.getMemory("mem-1")
    await api.createMemory({ title: "t", summary: "s", content: "c" })
    await api.updateMemory("mem-1", { title: "t", summary: "s", content: "c" })
    await api.deleteMemory("mem-1")
    await api.deleteTrigger("trg-1")
    await expect(api.listTasks("abc")).resolves.toEqual({ items: [{ id: "tsk-1" }], nextCursor: null })
    await api.createMergeRequest("sbx-1", { sourceBranch: "a", targetBranch: "main", title: "t", description: "" })
    await api.listQueue()
    await api.cancelTask("tsk-1")
    await api.confirmTask("tsk-1")
    await api.cancelQueue("trg-1")
    await api.confirmQueue("trg-1")

    const calls = fetcher.mock.calls.map((c) => `${c[1]?.method ?? "GET"} ${c[0]}`)
    expect(calls).toEqual([
      "GET /api/v1/connections?_limit=200",
      "GET /api/v1/connections/servers",
      "POST /api/v1/connections",
      "PATCH /api/v1/connections/con-1",
      "GET /api/v1/connections/con-1/permissions",
      "GET /api/v1/connections/con-1/usage",
      "GET /api/v1/connections/match?repoUrl=https%3A%2F%2Fgitlab.com%2Fa%2Fb&teamId=&connectionId=",
      "GET /api/v1/connections/match?repoUrl=https%3A%2F%2Fgitlab.com%2Fa%2Fb&teamId=t1&connectionId=con-1",
      "GET /api/v1/connections/con-1/repositories?search=a+b&page=2&teamId=",
      "POST /api/v1/connections/con-1/repositories/impact",
      "DELETE /api/v1/connections/con-1",
      "PATCH /api/v1/sandboxes/sbx-1",
      "GET /api/v1/notifications",
      "PUT /api/v1/notifications/google-chat",
      "DELETE /api/v1/notifications/google-chat",
      "GET /api/v1/chat/channels",
      "PUT /api/v1/chat/channels/slack",
      "POST /api/v1/chat/channels/slack/test",
      "DELETE /api/v1/chat/channels/slack",
      "GET /api/v1/chat/accounts",
      "POST /api/v1/chat/accounts/google-chat/code",
      "DELETE /api/v1/chat/accounts/google-chat",
      "GET /api/v1/secrets?_limit=200",
      "PUT /api/v1/secrets/NPM_TOKEN",
      "DELETE /api/v1/secrets/NPM_TOKEN",
      "GET /api/v1/triggers?_limit=200",
      "POST /api/v1/triggers",
      "GET /api/v1/triggers/trg-1/webhook",
      "PATCH /api/v1/triggers/trg-1",
      "GET /api/v1/memory-settings",
      "GET /api/v1/memories?_limit=200",
      "PUT /api/v1/memory-settings",
      "GET /api/v1/memories/mem-1",
      "POST /api/v1/memories",
      "PUT /api/v1/memories/mem-1",
      "DELETE /api/v1/memories/mem-1",
      "DELETE /api/v1/triggers/trg-1",
      "GET /api/v1/tasks?_cursor=abc",
      "POST /api/v1/sandboxes/sbx-1/merge-requests",
      "GET /api/v1/queue?_limit=200",
      "POST /api/v1/tasks/tsk-1/cancel",
      "POST /api/v1/tasks/tsk-1/confirm",
      "POST /api/v1/triggers/trg-1/queue/cancel",
      "POST /api/v1/triggers/trg-1/queue/confirm",
    ])
    for (const c of fetcher.mock.calls.filter((c) => c[1]?.method && c[1].method !== "GET")) {
      expect(c[1].headers["X-Requested-With"]).toBe("remote-agents")
    }
  })
})

it("chama as rotas do quadro do gatilho", async () => {
  const fetcher = vi.fn().mockImplementation(async () => jsonResponse(200, list([{ id: "5" }])))
  const api = createHttpApi(fetcher)
  const flow = { boardId: "5", stages: { queue: "label:Fila" } }
  await expect(api.listBoards("trg-1")).resolves.toEqual([{ id: "5" }])
  await api.checkFlow("trg-1", flow)
  await api.setFlow("trg-1", { ...flow, startQueued: true })
  await api.clearFlow("trg-1")
  expect(fetcher.mock.calls.map((c) => `${c[1]?.method ?? "GET"} ${c[0]} ${c[1]?.body ?? ""}`.trim())).toEqual([
    "GET /api/v1/triggers/trg-1/boards?_limit=200",
    `POST /api/v1/triggers/trg-1/flow/check ${JSON.stringify(flow)}`,
    `PUT /api/v1/triggers/trg-1/flow ${JSON.stringify({ ...flow, startQueued: true })}`,
    "DELETE /api/v1/triggers/trg-1/flow",
  ])
})

it("chama as rotas das listas de repositórios", async () => {
  const fetcher = vi.fn().mockImplementation(async () => jsonResponse(200, ALL_REPOS))
  const api = createHttpApi(fetcher)
  const only = { all: false, only: ["gitlab.com/acme"] }
  const change = { ...only, previous: ALL_REPOS }
  await api.getOrganizationRepos()
  await api.setOrganizationRepos(change)
  await api.getOrganizationReposImpact(only)
  await api.getTeamRepos("t1")
  await api.setTeamRepos("t1", change)
  await api.getTeamReposImpact("t1", only)
  expect(fetcher.mock.calls.map((c) => `${c[1]?.method ?? "GET"} ${c[0]}`)).toEqual([
    "GET /api/v1/organization/repositories",
    "PUT /api/v1/organization/repositories",
    "POST /api/v1/organization/repositories/impact",
    "GET /api/v1/teams/t1/repositories",
    "PUT /api/v1/teams/t1/repositories",
    "POST /api/v1/teams/t1/repositories/impact",
  ])
  expect(JSON.parse(fetcher.mock.calls[4][1].body)).toEqual(change)
})

it("chama as rotas dos tokens de API", async () => {
  const fetcher = vi.fn().mockImplementation(async () => jsonResponse(200, list([])))
  const api = createHttpApi(fetcher)
  await api.listApiTokens()
  await api.listAllApiTokens()
  await api.createApiToken({ name: "CI", scopes: ["tasks:read"], expiresInDays: 7 })
  await api.revokeApiToken("tok-1")
  await api.getApiTokenPolicy()
  await api.setApiTokenPolicy({ enabled: true, maxDays: 30, loginDays: 30 })
  expect(fetcher.mock.calls.map(([url, init]) => `${init?.method ?? "GET"} ${url}`)).toEqual([
    "GET /api/v1/tokens?_limit=200",
    "GET /api/v1/access/tokens?_limit=200",
    "POST /api/v1/tokens",
    "DELETE /api/v1/tokens/tok-1",
    "GET /api/v1/token-policy",
    "PUT /api/v1/token-policy",
  ])
})

it("chama as rotas de acesso e de login", async () => {
  const fetcher = vi.fn().mockImplementation(async () => jsonResponse(200, list([])))
  const api = createHttpApi(fetcher)
  const provider = {
    name: "G",
    kind: "google" as const,
    issuerUrl: "",
    clientId: "c",
    allowed: [],
    adminRole: "",
    requireAcr: [],
    requireAmr: [],
    enabled: true,
  }
  await api.getLoginOptions()
  await api.loginWithPassword("ana@x.com", "s")
  await api.changePassword("a", "b")
  await api.startLoginFactor()
  await api.finishLogin("123456")
  await api.getSecondFactor()
  await api.startSecondFactor("s", "1")
  await api.confirmSecondFactor("1", true)
  await api.renewRecoveryCodes("s", "1")
  await api.disableSecondFactor("s", "1")
  await api.resetPersonSecondFactor("u/1")
  await api.listSchedules()
  await api.saveSchedule(null, {} as never)
  await api.saveSchedule("trg-1", {} as never)
  await api.runSchedule("trg-1")
  await api.deleteSchedule("trg-1")
  await api.renameSandbox("sbx-1", "Login")
  await api.getWork("sbx-1")
  await api.getLimits()
  await api.setLimits({} as never)
  await api.resetLimits()
  await api.previewLimits({} as never)
  await api.getPolicy()
  await api.getPolicy("time/1")
  await api.countDockerSandboxes()
  await api.countDockerSandboxes("time/1")
  await api.countWebEditors()
  await api.countWebEditors("time/1")
  await api.keepSandbox("sbx-1", { pinned: true })
  await api.getBlueprintNetwork("bp/1")
  await api.setBlueprintNetwork("bp-1", { hosts: [], revision: 2 })
  await api.clearBlueprintNetwork("bp-1", 3)
  await api.listNetworkHosts()
  await api.allowNetworkHost("pypi.org")
  await api.removeNetworkHost(".exemplo.com")
  await api.listNetworkBlocks()
  await api.getNetworkIdentity()
  await api.listNetworkRequests()
  await api.requestNetworkHost({ blueprintId: "bp-1", host: "a.example.com", reason: "para que serve" })
  await api.withdrawNetworkRequest("nrq/1")
  await api.approveNetworkRequest("nrq-1", { days: 30 })
  await api.rejectNetworkRequest("nrq-1", "não")
  await api.listNetworkGrants()
  await api.revokeNetworkGrant("bp/1", ".example.com")
  await api.getSandboxNetwork("sbx/1")
  await api.getAccess()
  await api.setLocalLogin(true)
  await api.saveLoginProvider(null, provider)
  await api.saveLoginProvider("idp-1", provider)
  await api.deleteLoginProvider("idp-1")
  await api.getLoginGroups("sso")
  await api.setLoginGroups("idp/1", { source: "login", claim: "groups", adminGroup: "", links: [] })
  await api.getDirectory("sso")
  await api.setDirectory("idp/1", { enabled: true, claim: "sub", maxBlocksPerHour: 10, maxLeavesPerHour: 10 })
  await api.createDirectoryToken("sso", 90)
  await api.revokeDirectoryToken("sso", "sct/1")
  await api.createPerson({ name: "Ana", email: "ana@x.com", role: "dev" })
  await api.setPersonAccess("u1", { role: "dev", disabled: true })
  await api.resetPersonPassword("u1")
  expect(fetcher.mock.calls.map(([url, init]) => `${init?.method ?? "GET"} ${url}`)).toEqual([
    "GET /api/auth/options",
    "POST /api/auth/password",
    "PUT /api/v1/me/password",
    "POST /api/auth/second-factor/setup",
    "POST /api/auth/second-factor",
    "GET /api/v1/me/second-factor",
    "POST /api/v1/me/second-factor",
    "POST /api/v1/me/second-factor/confirm",
    "POST /api/v1/me/second-factor/recovery-codes",
    "POST /api/v1/me/second-factor/disable",
    "DELETE /api/v1/access/people/u%2F1/second-factor",
    "GET /api/v1/schedules?_limit=200",
    "POST /api/v1/schedules",
    "PUT /api/v1/schedules/trg-1",
    "POST /api/v1/schedules/trg-1/run",
    "DELETE /api/v1/schedules/trg-1",
    "PATCH /api/v1/sandboxes/sbx-1",
    "GET /api/v1/sandboxes/sbx-1?_expand=links,activity",
    "GET /api/v1/limits",
    "PUT /api/v1/limits",
    "DELETE /api/v1/limits",
    "POST /api/v1/limits/preview",
    "GET /api/v1/policy",
    "GET /api/v1/policy?teamId=time%2F1",
    "GET /api/v1/policy/docker",
    "GET /api/v1/policy/docker?teamId=time%2F1",
    "GET /api/v1/policy/web-editor",
    "GET /api/v1/policy/web-editor?teamId=time%2F1",
    "PATCH /api/v1/sandboxes/sbx-1",
    "GET /api/v1/blueprints/bp%2F1/network",
    "PUT /api/v1/blueprints/bp-1/network",
    "DELETE /api/v1/blueprints/bp-1/network?revision=3",
    "GET /api/v1/network/hosts?_limit=200",
    "POST /api/v1/network/hosts",
    "DELETE /api/v1/network/hosts/.exemplo.com",
    "GET /api/v1/network/blocks?_limit=200",
    "GET /api/v1/network/identity",
    "GET /api/v1/network/requests?_limit=200",
    "POST /api/v1/network/requests",
    "DELETE /api/v1/network/requests/nrq%2F1",
    "POST /api/v1/network/requests/nrq-1/approve",
    "POST /api/v1/network/requests/nrq-1/reject",
    "GET /api/v1/network/grants?_limit=200",
    "DELETE /api/v1/network/grants/bp%2F1/.example.com",
    "GET /api/v1/sandboxes/sbx%2F1/network",
    "GET /api/v1/access",
    "GET /api/v1/access/providers?_limit=200",
    "GET /api/v1/access/people?_limit=200",
    "PATCH /api/v1/access",
    "POST /api/v1/access/providers",
    "PUT /api/v1/access/providers/idp-1",
    "DELETE /api/v1/access/providers/idp-1",
    "GET /api/v1/access/groups/sso",
    "PUT /api/v1/access/groups/idp%2F1",
    "GET /api/v1/access/scim/sso",
    "PUT /api/v1/access/scim/idp%2F1",
    "POST /api/v1/access/scim/sso/tokens",
    "DELETE /api/v1/access/scim/sso/tokens/sct%2F1",
    "POST /api/v1/access/people",
    "PUT /api/v1/access/people/u1",
    "POST /api/v1/access/people/u1/password",
  ])
  expect(fetcher.mock.calls[2][1].body).toBe('{"current":"a","new":"b","revokeTokens":false}')
})

it("cuida da organização, dos times e dos membros", async () => {
  const fetcher = vi.fn(async () => jsonResponse(200, { results: [], meta: { page: { nextCursor: null } } }))
  const api = createHttpApi(fetcher)
  const policy = { maintainersEdit: false }
  await api.getOrganization()
  await api.setOrganization({ name: "Acme", policy })
  await api.listTeams()
  await api.createTeam("Web")
  await api.updateTeam("t/1", { name: "Web", policy })
  await api.deleteTeam("t1")
  await api.listTeamMembers("t1")
  await api.addTeamMember("t1", "bia@example.com", "member")
  await api.setTeamMember("t1", "u1", "maintainer")
  await api.removeTeamMember("t1", "u1")
  const calls = fetcher.mock.calls as unknown as [string, RequestInit | undefined][]
  expect(calls.map(([url, init]) => [init?.method ?? "GET", url, init?.body ?? ""].join(" ").trim())).toEqual([
    "GET /api/v1/organization",
    'PUT /api/v1/organization {"name":"Acme","policy":{"maintainersEdit":false}}',
    "GET /api/v1/teams?_limit=200",
    'POST /api/v1/teams {"name":"Web"}',
    'PUT /api/v1/teams/t%2F1 {"name":"Web","policy":{"maintainersEdit":false}}',
    "DELETE /api/v1/teams/t1",
    "GET /api/v1/teams/t1/members?_limit=200",
    'POST /api/v1/teams/t1/members {"email":"bia@example.com","role":"member"}',
    'PUT /api/v1/teams/t1/members/u1 {"role":"maintainer"}',
    "DELETE /api/v1/teams/t1/members/u1",
  ])
  // Sem dizer nada do editor, ele ficaria como está, e a tela não voltaria a herdar.
  await api.updateTeam("t1", { name: "Web", policy: { ...policy, sandbox: { docker: false, editorSeconds: 900 } } })
  expect(JSON.parse(String(calls.at(-1)?.[1]?.body)).policy.sandbox).toEqual({
    docker: false,
    editor: null,
    editorSeconds: 900,
    webEditor: null,
    webEditorSeconds: null,
    webEditorMemoryMb: null,
  })
})

it("chama as rotas dos webhooks", async () => {
  const fetcher = vi.fn().mockImplementation(async () => jsonResponse(200, list([])))
  const api = createHttpApi(fetcher)
  await api.listWebhooks()
  await api.createWebhook({ name: "CI", url: "https://ci.example.com", scope: "personal", events: ["task.failed"] })
  await api.updateWebhook("whk-1", { state: "paused" })
  await api.rotateWebhookSecret("whk-1")
  await api.pingWebhook("whk-1")
  await api.listWebhookDeliveries("whk-1", "abc")
  await api.resendWebhookDelivery("whk-1", "whd-1")
  await api.deleteWebhook("whk-1")
  await api.getWebhookPolicy()
  await api.setWebhookPolicy({ enabled: true, hosts: [] })
  expect(fetcher.mock.calls.map(([url, init]) => `${init?.method ?? "GET"} ${url}`)).toEqual([
    "GET /api/v1/webhooks?_limit=200",
    "POST /api/v1/webhooks",
    "PATCH /api/v1/webhooks/whk-1",
    "POST /api/v1/webhooks/whk-1/secret",
    "POST /api/v1/webhooks/whk-1/ping",
    "GET /api/v1/webhooks/whk-1/deliveries?_cursor=abc",
    "POST /api/v1/webhooks/whk-1/deliveries/whd-1/resend",
    "DELETE /api/v1/webhooks/whk-1",
    "GET /api/v1/webhook-policy",
    "PUT /api/v1/webhook-policy",
  ])
})

describe("perfis", () => {
  const files = { "SKILL.md": "x" }
  const policy = { personalSkills: true, commands: false, personalPlaybooks: true, personalMcp: true, mcpLogins: false }
  const playbook = { name: "P", description: "", text: "Faça", fields: [] }
  const filled = { version: 1, values: { a: "b" }, teamId: "" }
  const mcp = {
    name: "d",
    description: "d",
    url: "https://a",
    auth: "headers" as const,
    scopes: [],
    headers: [],
    tools: [],
    enabled: true,
    unattended: false,
  }
  const variable = { name: "A", value: "x", repo: "gitlab.example.com/acme/api" }
  type Api = ReturnType<typeof createHttpApi>
  it.each<[string, (api: Api) => Promise<unknown>, string, string, unknown]>([
    ["perfil", (a) => a.getProfile("team/1"), "GET", "/profiles/team%2F1", undefined],
    [
      "instruções",
      (a) => a.saveInstructions("me", "t", 2),
      "PUT",
      "/profiles/me/instructions",
      { text: "t", version: 2 },
    ],
    ["criar", (a) => a.createSkill("me", files), "POST", "/profiles/me/skills", { files }],
    ["item", (a) => a.getProfileItem("p1"), "GET", "/profile-items/p1", undefined],
    ["versão", (a) => a.getProfileItem("p1", 3), "GET", "/profile-items/p1?version=3", undefined],
    ["editar", (a) => a.updateSkill("p1", files, 3), "PUT", "/profile-items/p1", { files, version: 3 }],
    [
      "estado",
      (a) => a.setSkillState("p1", { enabled: true, required: false }),
      "PUT",
      "/profile-items/p1/state",
      { enabled: true, required: false },
    ],
    ["apagar", (a) => a.deleteProfileItem("p1"), "DELETE", "/profile-items/p1", undefined],
    ["voltar", (a) => a.restoreProfileItem("p1", 1), "POST", "/profile-items/p1/restore", { version: 1 }],
    ["dispensar", (a) => a.dismissSkill("p1", true), "PUT", "/profile-items/p1/dismissed", { dismissed: true }],
    ["prévia", (a) => a.previewProfile("t1", "b 1"), "GET", "/profile-preview?teamId=t1&blueprint=b+1", undefined],
    ["regras", (a) => a.getProfilePolicy(), "GET", "/profile-policy", undefined],
    ["mudar regras", (a) => a.setProfilePolicy(policy as never), "PUT", "/profile-policy", policy],
    ["regras do time", (a) => a.getTeamProfilePolicy("t1"), "GET", "/teams/t1/profile-policy", undefined],
    ["mudar as do time", (a) => a.setTeamProfilePolicy("t1", policy), "PUT", "/teams/t1/profile-policy", policy],
    ["servidores MCP", (a) => a.listMcpServers("me"), "GET", "/profiles/me/mcp-servers", undefined],
    ["cadastrar", (a) => a.createMcpServer("t1", mcp), "POST", "/profiles/t1/mcp-servers", mcp],
    [
      "mudar o servidor",
      (a) => a.updateMcpServer("m1", { ...mcp, version: 2 }),
      "PUT",
      "/mcp-servers/m1",
      { ...mcp, version: 2 },
    ],
    ["apagar o servidor", (a) => a.deleteMcpServer("m1"), "DELETE", "/mcp-servers/m1", undefined],
    ["testar", (a) => a.testMcpServer("m1"), "POST", "/mcp-servers/m1/test", undefined],
    [
      "aprovar",
      (a) => a.approveMcpIssuer("m1", { issuer: "https://i", host: "i", resource: "https://m" }),
      "PUT",
      "/mcp-servers/m1/issuer",
      { issuer: "https://i", host: "i", resource: "https://m" },
    ],
    ["conectar", (a) => a.connectMcp("m1"), "POST", "/mcp-servers/m1/login", undefined],
    ["tarefas", (a) => a.setMcpLoginTasks("m1", true), "PATCH", "/mcp-servers/m1/login", { unattended: true }],
    ["desconectar", (a) => a.disconnectMcp("m1"), "DELETE", "/mcp-servers/m1/login", undefined],
    ["conexões", (a) => a.listMcpLogins(), "GET", "/mcp-logins", undefined],
    ["autorização", (a) => a.getMcpAuthorization("a/1"), "GET", "/mcp-authorizations/a%2F1", undefined],
    ["variáveis", (a) => a.listVariables(), "GET", "/variables", undefined],
    ["guardar variável", (a) => a.putVariable(variable), "PUT", "/variables", variable],
    ["apagar variável", (a) => a.deleteVariable("v1"), "DELETE", "/variables/v1", undefined],
    ["as do time", (a) => a.listTeamVariables("t1"), "GET", "/teams/t1/variables", undefined],
    ["guardar no time", (a) => a.putTeamVariable("t1", variable), "PUT", "/teams/t1/variables", variable],
    ["apagar do time", (a) => a.deleteTeamVariable("t1", "v1"), "DELETE", "/teams/t1/variables/v1", undefined],
    ["liberar", (a) => a.freeSandboxVariable("s1", "CHAVE"), "PUT", "/sandboxes/s1/variables/CHAVE", undefined],
    ["desfazer", (a) => a.holdSandboxVariable("s1", "CHAVE"), "DELETE", "/sandboxes/s1/variables/CHAVE", undefined],
    ["editores", (a) => a.getSandboxEditors("s1"), "GET", "/sandboxes/s1/editor", undefined],
    ["código do editor", (a) => a.createEditorCode("s1"), "POST", "/sandboxes/s1/editor", undefined],
    ["fim do editor", (a) => a.endEditor("s1", "edt/1"), "DELETE", "/sandboxes/s1/editor/edt%2F1", undefined],
    ["origem", (a) => a.getSandboxVariables("s1"), "GET", "/sandboxes/s1/variables", undefined],
    ["sandbox", (a) => a.getSandboxProfile("s1"), "GET", "/sandboxes/s1/profile", undefined],
    ["usar", (a) => a.listPlaybooks(), "GET", "/playbooks", undefined],
    ["exemplos", (a) => a.listPlaybookExamples(), "GET", "/playbook-examples", undefined],
    ["criar playbook", (a) => a.createPlaybook("me", playbook), "POST", "/profiles/me/playbooks", playbook],
    [
      "editar playbook",
      (a) => a.updatePlaybook("p1", playbook, 3),
      "PUT",
      "/profile-items/p1/playbook",
      { playbook, version: 3 },
    ],
    ["pedido pronto", (a) => a.renderPlaybook("p1", filled), "POST", "/profile-items/p1/render", filled],
    ["em uso", (a) => a.getPlaybookUses("p1"), "GET", "/profile-items/p1/uses", undefined],
    ["aplicar", (a) => a.applySandboxProfile("s1"), "POST", "/sandboxes/s1/profile", undefined],
  ])("%s", async (_name, call, method, path, body) => {
    const fetcher = vi.fn().mockResolvedValue(jsonResponse(200, {}))
    await call(createHttpApi(fetcher))
    const [url, init] = fetcher.mock.calls[0]
    expect(url).toBe(`/api/v1${path}`)
    expect(init?.method ?? "GET").toBe(method)
    expect(init?.body).toEqual(body === undefined ? undefined : JSON.stringify(body))
  })

  it("lê o pedido guardado da sandbox, se houver", async () => {
    const fetcher = vi
      .fn()
      .mockResolvedValueOnce(jsonResponse(200, { text: "Faça" }))
      .mockResolvedValueOnce(jsonResponse(404, {}))
      .mockResolvedValueOnce(jsonResponse(500, {}))
    const api = createHttpApi(fetcher)
    await expect(api.getSandboxPrompt("s1")).resolves.toEqual({ text: "Faça" })
    await expect(api.getSandboxPrompt("s1")).resolves.toBeNull()
    await expect(api.getSandboxPrompt("s1")).rejects.toMatchObject({ status: 500 })
    expect(fetcher.mock.calls[0][0]).toBe("/api/v1/sandboxes/s1/prompt")
  })

  it("lê o arquivo importado e as versões", async () => {
    const fetcher = vi
      .fn()
      .mockResolvedValueOnce(jsonResponse(200, { files }))
      .mockResolvedValueOnce(jsonResponse(200, { versions: [{ version: 1 }] }))
    const api = createHttpApi(fetcher)
    const file = new File(["zip"], "a.zip")
    await expect(api.importSkill("me", file)).resolves.toEqual(files)
    expect(fetcher.mock.calls[0]).toEqual([
      "/api/v1/profiles/me/imports",
      expect.objectContaining({ method: "POST", body: file }),
    ])
    await expect(api.listProfileVersions("p1")).resolves.toEqual([{ version: 1 }])
  })
})

it("chama as rotas de compartilhar sessões", async () => {
  const made = [{ id: "shr1" }]
  const fetcher = vi.fn<typeof fetch>(async (url, init) => {
    if (init?.method === "DELETE") return new Response(null, { status: 204 })
    if (init?.method === "POST") return jsonResponse(201, { shares: made })
    return String(url).includes("/shared-sessions")
      ? jsonResponse(200, { results: made, meta: { page: { nextCursor: null } } })
      : jsonResponse(200, { shares: made })
  })
  const api = createHttpApi(fetcher)
  await expect(api.getSessionShares("s1", "issue 7/b")).resolves.toEqual({ shares: made })
  await expect(api.shareSession("s1", "fix", { teamId: "t1", seconds: 60 })).resolves.toEqual(made)
  await api.stopSharing("s1", "fix")
  await api.stopShare("s1", "shr1")
  await api.giveControl("s1", "shr1", 900)
  await api.takeControl("s1", "shr1")
  await api.returnControl("shr1")
  await expect(api.listSharedSessions()).resolves.toEqual(made)
  expect(fetcher.mock.calls.map(([url, init]) => `${init?.method ?? "GET"} ${String(url)}`)).toEqual([
    "GET /api/v1/sandboxes/s1/sessions/issue%207%2Fb/shares",
    "POST /api/v1/sandboxes/s1/sessions/fix/shares",
    "DELETE /api/v1/sandboxes/s1/sessions/fix/shares",
    "DELETE /api/v1/sandboxes/s1/shares/shr1",
    "POST /api/v1/sandboxes/s1/shares/shr1/control",
    "DELETE /api/v1/sandboxes/s1/shares/shr1/control",
    "DELETE /api/v1/shared-sessions/shr1/control",
    "GET /api/v1/shared-sessions?_limit=200",
  ])
  expect(fetcher.mock.calls[1][1]?.body).toBe('{"teamId":"t1","seconds":60}')
})

it("pede o uso com o alcance e o período, e baixa o mesmo em CSV", async () => {
  const fetcher = vi
    .fn()
    .mockResolvedValueOnce(jsonResponse(200, { scope: "team" }))
    .mockResolvedValueOnce(new Response("grupo,de"))
    .mockResolvedValueOnce(jsonResponse(404, { error: { code: "not_found", message: "não existe" } }))
  const api = createHttpApi(fetcher)
  const period = { from: "2026-03-01", to: "2026-03-31", timeZone: "America/Sao_Paulo" }
  const query = "from=2026-03-01&to=2026-03-31&timeZone=America%2FSao_Paulo"
  await expect(api.getUsage({ scope: "team", teamId: "team-1", ...period })).resolves.toEqual({ scope: "team" })
  expect(fetcher).toHaveBeenLastCalledWith(`/api/v1/usage?scope=team&teamId=team-1&${query}`, undefined)
  await expect((await api.exportUsage({ scope: "me", ...period })).text()).resolves.toBe("grupo,de")
  expect(fetcher).toHaveBeenLastCalledWith(`/api/v1/usage/export?scope=me&${query}`, undefined)
  await expect(api.exportUsage({ scope: "me", ...period })).rejects.toThrow("não existe")
})

it("chama as rotas das sugestões", async () => {
  const made = { id: "sug1" }
  const fetcher = vi.fn<typeof fetch>(async (url, init) => {
    if (init?.method === "DELETE" || String(url).endsWith("/refuse")) return new Response(null, { status: 204 })
    return init?.method === "POST" ? jsonResponse(201, made) : jsonResponse(200, { suggestions: [made] })
  })
  const api = createHttpApi(fetcher)
  await expect(api.suggest("shr1", "oi")).resolves.toEqual(made)
  await expect(api.listSuggestions("shr1")).resolves.toEqual([made])
  await api.withdrawSuggestion("shr1", "sug1")
  await expect(api.acceptSuggestion("s1", "sug1", { digest: "d", lineEmpty: true })).resolves.toEqual(made)
  await api.refuseSuggestion("s1", "sug1")
  expect(fetcher.mock.calls.map(([url, init]) => `${init?.method ?? "GET"} ${String(url)}`)).toEqual([
    "POST /api/v1/shared-sessions/shr1/suggestions",
    "GET /api/v1/shared-sessions/shr1/suggestions",
    "DELETE /api/v1/shared-sessions/shr1/suggestions/sug1",
    "POST /api/v1/sandboxes/s1/suggestions/sug1/accept",
    "POST /api/v1/sandboxes/s1/suggestions/sug1/refuse",
  ])
  expect(fetcher.mock.calls[0][1]?.body).toBe('{"text":"oi"}')
  expect(fetcher.mock.calls[3][1]?.body).toBe('{"digest":"d","lineEmpty":true}')
})

it("lê e muda o preço e os orçamentos, e lê o custo da sandbox", async () => {
  const fetcher = vi.fn(async () => new Response(null, { status: 204 }))
  const api = createHttpApi(fetcher)
  await api.getBudgets()
  await api.setUsagePrice({ currency: "BRL", cpuHour: 1, gbHour: 2, timeZone: "UTC" }, true)
  await api.deleteUsagePrice()
  await api.getTeamBudget("t/1")
  await api.setTeamBudget("t1", { amount: 5, block: true })
  await api.deleteTeamBudget("t1")
  await api.getSandboxCost("s1")
  const calls = fetcher.mock.calls as unknown as [string, RequestInit | undefined][]
  expect(calls.map(([url, init]) => `${init?.method ?? "GET"} ${url} ${init?.body ?? ""}`.trim())).toEqual([
    "GET /api/v1/budgets",
    'PUT /api/v1/budgets/price {"currency":"BRL","cpuHour":1,"gbHour":2,"timeZone":"UTC","confirmCurrency":true}',
    "DELETE /api/v1/budgets/price",
    "GET /api/v1/teams/t%2F1/budget",
    'PUT /api/v1/teams/t1/budget {"amount":5,"block":true}',
    "DELETE /api/v1/teams/t1/budget",
    "GET /api/v1/sandboxes/s1/cost",
  ])
})

it("oferece, cancela, lista, aceita e recusa um trabalho, e lê o resumo", async () => {
  const fetcher = vi.fn<typeof fetch>(async (url, init) => {
    const path = String(url)
    if (path.endsWith("/s2/brief"))
      return jsonResponse(404, { error: { code: "not_found", message: "não encontrado" } })
    if (path.endsWith("/s3/brief")) return jsonResponse(500, { error: { code: "internal", message: "falhou" } })
    if (path.includes("/handoffs?")) return jsonResponse(200, list([{ id: "hof-1" }]))
    return init?.method === "DELETE" ? jsonResponse(204) : jsonResponse(200, { id: "x" })
  })
  const api = createHttpApi(fetcher)
  await api.getHandoff("s1")
  await api.offerHandoff("s1", { email: "bia@x.com", branch: "b", commit: "c", summary: "r" })
  await api.cancelHandoff("s1")
  await expect(api.listHandoffs()).resolves.toEqual([{ id: "hof-1" }])
  await api.acceptHandoff("hof-1", { teamId: "t1" })
  await api.refuseHandoff("hof-1")
  await expect(api.getSandboxBrief("s1")).resolves.toEqual({ id: "x" })
  await api.createSession("s1", undefined, undefined, { withBrief: true })
  expect(fetcher.mock.calls.map(([url, init]) => `${init?.method ?? "GET"} ${String(url)}`)).toEqual([
    "GET /api/v1/sandboxes/s1/handoff",
    "POST /api/v1/sandboxes/s1/handoff",
    "DELETE /api/v1/sandboxes/s1/handoff",
    "GET /api/v1/handoffs?_limit=200",
    "POST /api/v1/handoffs/hof-1/accept",
    "POST /api/v1/handoffs/hof-1/refuse",
    "GET /api/v1/sandboxes/s1/brief",
    "POST /api/v1/sandboxes/s1/sessions",
  ])
  expect(fetcher.mock.calls[7][1]?.body).toBe('{"withBrief":true}')
  // Só "não há resumo" vira null; a falha continua sendo falha.
  await expect(api.getSandboxBrief("s2")).resolves.toBeNull()
  await expect(api.getSandboxBrief("s3")).rejects.toMatchObject({ status: 500 })
})

it("lista, mostra e apaga os prints de uma sandbox", async () => {
  const print = { id: "prt/1", sandboxId: "sbx 1" } as BrowserPrint
  const fetcher = vi
    .fn()
    .mockResolvedValueOnce(Response.json({ results: [print], meta: { page: { nextCursor: null } } }))
    .mockResolvedValueOnce(new Response(null, { status: 204 }))
  const api = createHttpApi(fetcher)
  await expect(api.listPrints("sbx 1")).resolves.toEqual([print])
  expect(fetcher.mock.calls[0][0]).toBe("/api/v1/sandboxes/sbx%201/prints?_limit=200")
  expect(api.printUrl(print)).toBe("/api/v1/sandboxes/sbx%201/prints/prt%2F1")
  await api.deletePrint(print)
  expect(fetcher.mock.calls[1]).toEqual([
    "/api/v1/sandboxes/sbx%201/prints/prt%2F1",
    { method: "DELETE", headers: { "X-Requested-With": "remote-agents" } },
  ])
})

it("lê e encerra os destinos de um time", async () => {
  const fetcher = vi.fn(async () => new Response(null, { status: 204 }))
  const api = createHttpApi(fetcher)
  await api.getTeamNetwork("t/1")
  await api.revokeTeamHost("t/1", ".example.com")
  const calls = fetcher.mock.calls as unknown as [string, RequestInit | undefined][]
  expect(calls.map(([url, init]) => `${init?.method ?? "GET"} ${url}`)).toEqual([
    "GET /api/v1/teams/t%2F1/network",
    "DELETE /api/v1/teams/t%2F1/network/.example.com",
  ])
})

it("exporta a auditoria e muda os prazos dos registros", async () => {
  const fetcher = vi.fn(async (url: string) =>
    url.includes("export") ? new Response("linha") : jsonResponse(200, { shortens: true })
  )
  const api = createHttpApi(fetcher as never)
  const next = { auditDays: 180, taskDays: 0, usageDays: 400, revision: 2 }
  const file = await api.exportAudit({ format: "csv", from: "2026-03-01T03:00:00Z", before: "2026-04-01T03:00:00Z" })
  await expect(file.text()).resolves.toBe("linha")
  await api.getRetention()
  await expect(api.previewRetention(next)).resolves.toEqual({ shortens: true })
  await api.setRetention(next, true)
  const calls = fetcher.mock.calls as unknown as [string, RequestInit?][]
  expect(
    calls.map(([url, init]) => [`${init?.method ?? "GET"} ${url}`, init?.body && JSON.parse(String(init.body))])
  ).toEqual([
    ["GET /api/v1/audit/export?format=csv&at__gte=2026-03-01T03%3A00%3A00Z&at__lt=2026-04-01T03%3A00%3A00Z", undefined],
    ["GET /api/v1/retention", undefined],
    ["POST /api/v1/retention/preview", { auditDays: 180, taskDays: 0, usageDays: 400 }],
    ["PUT /api/v1/retention", { ...next, confirm: true }],
  ])
})

it("liga o que um convite mostra e lê mudanças e anexos por ele", async () => {
  const fetcher = vi.fn<typeof fetch>(async (url, init) => {
    if (init?.method === "PUT") return new Response(null, { status: 204 })
    if (String(url).endsWith("/attachments")) return jsonResponse(200, { attachments: [{ id: "a b.txt" }] })
    if (String(url).includes("/attachments/")) return new Response("oi")
    return jsonResponse(200, { repo: true })
  })
  const api = createHttpApi(fetcher)
  const { signal } = new AbortController()
  await api.setShareAccess("s1", "fix", { shareId: "shr1", changes: true, attachments: false })
  await api.getSharedChanges("shr1")
  await api.getSharedFileDiff("shr1", "src/a b.go")
  await expect(api.listSharedAttachments("shr1")).resolves.toEqual([{ id: "a b.txt" }])
  await expect((await api.downloadSharedAttachment("shr1", "a b.txt", signal)).text()).resolves.toBe("oi")
  expect(fetcher.mock.calls.map(([url, init]) => `${init?.method ?? "GET"} ${String(url)}`)).toEqual([
    "PUT /api/v1/sandboxes/s1/sessions/fix/shares/access",
    "GET /api/v1/shared-sessions/shr1/changes",
    "GET /api/v1/shared-sessions/shr1/changes?path=src%2Fa%20b.go",
    "GET /api/v1/shared-sessions/shr1/attachments",
    "GET /api/v1/shared-sessions/shr1/attachments/a%20b.txt",
  ])
  expect(fetcher.mock.calls[0][1]?.body).toBe('{"shareId":"shr1","changes":true,"attachments":false}')
  // O corte no meio não vira um arquivo curto.
  const broken = new Response(new ReadableStream({ start: (c) => c.error(new TypeError("network error")) }))
  fetcher.mockResolvedValueOnce(broken)
  await expect(api.downloadSharedAttachment("shr1", "x", signal)).rejects.toMatchObject({ code: "interrupted" })
})

it("consulta, renova e encerra logins", async () => {
  const fetcher = vi.fn<typeof fetch>(async () => Response.json({ results: [], meta: { page: {} }, ended: 2 }))
  const api = createHttpApi(fetcher)
  await api.getLoginTime()
  await api.touchLogin()
  await api.getAgentLogins()
  await api.confirmAgentLogin("claude", "org/1")
  await api.eraseAgentLogin("claude", "")
  await api.listLoginPlaces()
  await api.endLoginPlace("lgn/1")
  await api.endLoginPlaces(true)
  await api.endLoginPlaces(false)
  await expect(api.endPersonLogins("u/1")).resolves.toMatchObject({ ended: 2 })
  expect(fetcher.mock.calls.map(([url, init]) => `${init?.method ?? "GET"} ${url}`)).toEqual([
    "GET /api/v1/me/login",
    "POST /api/v1/me/login/activity",
    "GET /api/v1/agent-logins",
    "POST /api/v1/agent-logins/claude/confirm",
    "POST /api/v1/agent-logins/claude/erase",
    "GET /api/v1/me/logins?_limit=200",
    "DELETE /api/v1/me/logins/lgn%2F1",
    "DELETE /api/v1/me/logins?others=true",
    "DELETE /api/v1/me/logins",
    "DELETE /api/v1/access/people/u%2F1/logins",
  ])
  expect(fetcher.mock.calls[3][1]?.body).toBe('{"account":"org/1"}')
  expect(fetcher.mock.calls[4][1]?.body).toBe('{"account":""}')
})

it("chama as rotas da instalação de um App no time", async () => {
  const fetcher = vi.fn().mockImplementation(async () => jsonResponse(200, { items: [] }))
  const api = createHttpApi(fetcher)
  const choice = { appId: "app 1", installationId: 7 }
  await api.listTeamInstallations("t/1")
  await api.listInstallationRepositories("t1", choice)
  await api.installTeamAccount("t1", { ...choice, repositories: ALL_REPOS })
  await api.reinstallTeamAccount("t1", "con-1", { ...choice, repositories: { ...ALL_REPOS, previous: ALL_REPOS } })
  expect(fetcher.mock.calls.map((c) => `${c[1]?.method ?? "GET"} ${c[0]}`)).toEqual([
    "GET /api/v1/teams/t%2F1/installations",
    "GET /api/v1/teams/t1/installations/7/repositories?appId=app+1",
    "POST /api/v1/teams/t1/installations",
    "PUT /api/v1/teams/t1/connections/con-1/installation",
  ])
})

it("lê a lista de programas do editor, e não toma a página da interface por ela", async () => {
  const list = (body: string, status = 200) =>
    createHttpApi(async () => new Response(body, { status })).listEditorDownloads()
  const sum = "ab".repeat(32)
  expect(await list(`${sum}  ra-editor-linux-amd64\n${sum}  outro\n`)).toEqual([
    { name: "ra-editor-linux-amd64", sha256: sum },
  ])
  expect(await list("<!doctype html>")).toEqual([])
  expect(await list("", 404)).toEqual([])
  await expect(list("", 502)).rejects.toThrow("lista de programas")
})

it("cuida das tarefas divididas", async () => {
  const fetcher = vi.fn(async (url: RequestInfo | URL, init?: RequestInit) => {
    if (String(url).endsWith("/splits?_limit=200")) {
      return jsonResponse(200, { results: [{ id: "spl-1" }], meta: { page: { nextCursor: null } } })
    }
    return init?.method ? jsonResponse(204) : jsonResponse(200, { id: "spl-1" })
  })
  const api = createHttpApi(fetcher)
  const req = { title: "t", parts: [{ title: "a", text: "b" }] }
  await expect(api.listSplits()).resolves.toEqual([{ id: "spl-1" }])
  await api.getSplit("spl-1")
  await api.splitRoom(3, true)
  await api.createSplit(req)
  await api.confirmSplit("spl-1", req)
  await api.continueSplit("spl-1")
  await api.cancelSplit("spl-1")
  await api.separateSplit("spl-1")
  await api.deleteSplit("spl-1")
  await api.movePart("spl-1", "p1", "retry")
  expect(fetcher.mock.calls.map(([url, init]) => `${init?.method ?? "GET"} ${String(url)}`)).toEqual([
    "GET /api/v1/splits?_limit=200",
    "GET /api/v1/splits/spl-1",
    "GET /api/v1/splits/room?parts=3&separate=true",
    "POST /api/v1/splits",
    "POST /api/v1/splits/spl-1/confirm",
    "POST /api/v1/splits/spl-1/continue",
    "POST /api/v1/splits/spl-1/cancel",
    "POST /api/v1/splits/spl-1/separate",
    "DELETE /api/v1/splits/spl-1",
    "POST /api/v1/splits/spl-1/parts/p1/retry",
  ])
})

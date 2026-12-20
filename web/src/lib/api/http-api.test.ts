import { describe, expect, it, vi } from "vitest"

import { createHttpApi, MAX_UPLOAD_BYTES, request } from "./http-api"
import { ApiError } from "./types"

function jsonResponse(status: number, body?: unknown): Response {
  return new Response(body === undefined ? null : JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  })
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
    const fetcher = vi.fn().mockResolvedValue(jsonResponse(200, { items: [{ id: "sbx-api" }] }))
    await expect(createHttpApi(fetcher).listSandboxes()).resolves.toEqual([{ id: "sbx-api" }])
  })

  it("cria sessão com e sem nome", async () => {
    const fetcher = vi.fn().mockImplementation(async () => jsonResponse(201, { name: "s1" }))
    const api = createHttpApi(fetcher)
    await api.createSession("sbx-api", "fix-auth")
    await api.createSession("sbx-api")
    expect(fetcher.mock.calls[0][0]).toBe("/api/v1/sandboxes/sbx-api/sessions")
    expect(fetcher.mock.calls[0][1].body).toBe('{"name":"fix-auth"}')
    expect(fetcher.mock.calls[1][1].body).toBe("{}")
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
    await expect(api.uploadAttachment("sbx-api", file)).resolves.toEqual({ path: "/anexos/a.png" })
    expect(fetcher.mock.calls[0][0]).toBe("/api/v1/sandboxes/sbx-api/uploads?name=a+b.png")

    const big = new File(["x"], "big.bin")
    Object.defineProperty(big, "size", { value: MAX_UPLOAD_BYTES + 1 })
    await expect(api.uploadAttachment("sbx-api", big)).rejects.toMatchObject({ code: "too_large" })

    const unnamed = new File(["x"], "")
    await api.uploadAttachment("sbx-api", unnamed)
    expect(fetcher.mock.calls[1][0]).toContain("name=anexo")
  })
})

describe("operações do control plane", () => {
  it("consulta usuário, blueprints e encerra a sessão de login", async () => {
    const fetcher = vi.fn().mockImplementation(async (url: string) => {
      if (url.endsWith("/v1/me")) return jsonResponse(200, { id: "u1", name: "Ana" })
      if (url.endsWith("/v1/blueprints")) return jsonResponse(200, { items: [{ id: "linux-claude" }] })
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
      .mockResolvedValueOnce(jsonResponse(200, { items: [] }))
      .mockResolvedValueOnce(jsonResponse(201, { theme: { id: "thm-1" }, ignored: ["font-sans"] }))
      .mockImplementation(async (path: string) =>
        path.endsWith("/audit") ? jsonResponse(200, { items: [{ id: 1 }] }) : new Response(null, { status: 204 })
      )
    const api = createHttpApi(fetcher)
    await expect(api.getProductName()).resolves.toBe("ACME")
    await expect(api.listThemes()).resolves.toEqual([])
    await expect(api.installTheme('{"name":"acme"}')).resolves.toMatchObject({ ignored: ["font-sans"] })
    await api.activateTheme("thm-1")
    await api.activateTheme(null)
    await api.deleteTheme("thm-1")
    await expect(api.listAudit()).resolves.toEqual([{ id: 1 }])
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
    await expect(api.saveBlueprint("sbx-1", "API", "com deps")).resolves.toEqual({ id: "snap-1" })
    await expect(api.deleteBlueprint("snap-1")).resolves.toBeUndefined()
    expect(fetcher.mock.calls.map((c) => `${c[1].method} ${c[0]}`)).toEqual([
      "POST /api/v1/sandboxes/sbx-1/blueprint",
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
})

describe("propostas do agente", () => {
  it("lista, aprova e recusa", async () => {
    const fetcher = vi
      .fn()
      .mockResolvedValueOnce(jsonResponse(200, { items: [{ id: "prp-1" }] }))
      .mockResolvedValueOnce(jsonResponse(201, { id: "snap-1" }))
      .mockResolvedValueOnce(new Response(null, { status: 204 }))
    const api = createHttpApi(fetcher)
    await expect(api.listProposals()).resolves.toEqual([{ id: "prp-1" }])
    await expect(api.approveProposal("prp-1")).resolves.toEqual({ id: "snap-1" })
    await expect(api.rejectProposal("prp-1")).resolves.toBeUndefined()
    expect(fetcher.mock.calls.map((c) => c[0])).toEqual([
      "/api/v1/blueprint-proposals",
      "/api/v1/blueprint-proposals/prp-1/approve",
      "/api/v1/blueprint-proposals/prp-1",
    ])
  })
})

describe("integrações, segredos e automação", () => {
  it("chama as rotas certas com o cabeçalho anti-CSRF nas mutações", async () => {
    const fetcher = vi.fn().mockImplementation(async (url: string, init?: RequestInit) => {
      if (init?.method === "DELETE" || (init?.method === "PUT" && url.includes("/secrets/"))) {
        return new Response(null, { status: 204 })
      }
      if (url.endsWith("/v1/secrets")) return jsonResponse(200, { items: [{ name: "A" }, { name: "B" }] })
      if (url.endsWith("/v1/triggers") && !init) return jsonResponse(200, { items: [{ id: "trg-1" }] })
      if (url.endsWith("/v1/tasks")) return jsonResponse(200, { items: [{ id: "tsk-1" }] })
      return jsonResponse(200, { ok: true })
    })
    const api = createHttpApi(fetcher)
    await api.getGitLab()
    await api.connectGitLab("https://gitlab.com", "glpat")
    await api.disconnectGitLab()
    await api.getGitHub()
    await api.connectGitHub("https://github.com", "github_pat_x")
    await api.disconnectGitHub()
    await expect(api.listSecrets()).resolves.toEqual(["A", "B"])
    await api.putSecret("NPM_TOKEN", "x")
    await api.deleteSecret("NPM_TOKEN")
    await expect(api.listTriggers()).resolves.toEqual([{ id: "trg-1" }])
    await api.createTrigger({ repoUrl: "https://gitlab.com/a/b", blueprint: "linux-claude" })
    await api.getTriggerWebhook("trg-1")
    await api.setTriggerInstructions("trg-1", "x")
    await api.listMemories()
    await api.setMemoryEnabled(true)
    await api.getMemory("mem-1")
    await api.createMemory({ title: "t", summary: "s", content: "c" })
    await api.updateMemory("mem-1", { title: "t", summary: "s", content: "c" })
    await api.deleteMemory("mem-1")
    await api.deleteTrigger("trg-1")
    await expect(api.listTasks()).resolves.toEqual([{ id: "tsk-1" }])
    await api.createMergeRequest("sbx-1", { sourceBranch: "a", targetBranch: "main", title: "t", description: "" })

    const calls = fetcher.mock.calls.map((c) => `${c[1]?.method ?? "GET"} ${c[0]}`)
    expect(calls).toEqual([
      "GET /api/v1/integrations/gitlab",
      "PUT /api/v1/integrations/gitlab",
      "DELETE /api/v1/integrations/gitlab",
      "GET /api/v1/integrations/github",
      "PUT /api/v1/integrations/github",
      "DELETE /api/v1/integrations/github",
      "GET /api/v1/secrets",
      "PUT /api/v1/secrets/NPM_TOKEN",
      "DELETE /api/v1/secrets/NPM_TOKEN",
      "GET /api/v1/triggers",
      "POST /api/v1/triggers",
      "GET /api/v1/triggers/trg-1/webhook",
      "PUT /api/v1/triggers/trg-1/instructions",
      "GET /api/v1/memories",
      "PUT /api/v1/memories/enabled",
      "GET /api/v1/memories/mem-1",
      "POST /api/v1/memories",
      "PUT /api/v1/memories/mem-1",
      "DELETE /api/v1/memories/mem-1",
      "DELETE /api/v1/triggers/trg-1",
      "GET /api/v1/tasks",
      "POST /api/v1/sandboxes/sbx-1/merge-requests",
    ])
    for (const c of fetcher.mock.calls.filter((c) => c[1]?.method && c[1].method !== "GET")) {
      expect(c[1].headers["X-Requested-With"]).toBe("remote-agents")
    }
  })
})

it("chama as rotas de acesso e de login", async () => {
  const fetcher = vi.fn().mockImplementation(async () => jsonResponse(200, {}))
  const api = createHttpApi(fetcher)
  const provider = {
    name: "G",
    kind: "google" as const,
    issuerUrl: "",
    clientId: "c",
    allowed: [],
    adminRole: "",
    enabled: true,
  }
  await api.getLoginOptions()
  await api.loginWithPassword("ana@x.com", "s")
  await api.changePassword("a", "b")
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
  await api.getAccess()
  await api.setLocalLogin(true)
  await api.saveLoginProvider(null, provider)
  await api.saveLoginProvider("idp-1", provider)
  await api.deleteLoginProvider("idp-1")
  await api.createPerson({ name: "Ana", email: "ana@x.com", role: "dev" })
  await api.setPersonAccess("u1", { role: "dev", disabled: true })
  await api.resetPersonPassword("u1")
  await api.setTriggerListen("trg-1", "all", "")
  expect(fetcher.mock.calls.map(([url, init]) => `${init?.method ?? "GET"} ${url}`)).toEqual([
    "GET /api/auth/options",
    "POST /api/auth/password",
    "PUT /api/v1/me/password",
    "GET /api/v1/schedules",
    "POST /api/v1/schedules",
    "PUT /api/v1/schedules/trg-1",
    "POST /api/v1/schedules/trg-1/run",
    "DELETE /api/v1/schedules/trg-1",
    "PUT /api/v1/sandboxes/sbx-1/title",
    "GET /api/v1/sandboxes/sbx-1/work",
    "GET /api/v1/limits",
    "PUT /api/v1/limits",
    "DELETE /api/v1/limits",
    "GET /api/v1/access",
    "PUT /api/v1/access/local",
    "POST /api/v1/access/providers",
    "PUT /api/v1/access/providers/idp-1",
    "DELETE /api/v1/access/providers/idp-1",
    "POST /api/v1/access/people",
    "PUT /api/v1/access/people/u1",
    "POST /api/v1/access/people/u1/password",
    "PUT /api/v1/triggers/trg-1/listen",
  ])
  expect(fetcher.mock.calls[2][1].body).toBe('{"current":"a","new":"b"}')
})

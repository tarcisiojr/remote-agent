import { describe, expect, it, vi } from "vitest"

import { createRelayApi, MAX_UPLOAD_BYTES, request } from "./relay-api"
import { ApiError } from "./types"

function jsonResponse(status: number, body?: unknown): Response {
  return new Response(body === undefined ? null : JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  })
}

describe("request", () => {
  it("devolve o JSON em caso de sucesso e undefined em 204", async () => {
    const fetcher = vi.fn().mockResolvedValueOnce(jsonResponse(200, { ok: 1 })).mockResolvedValueOnce(jsonResponse(204))
    await expect(request("/x", undefined, fetcher)).resolves.toEqual({ ok: 1 })
    await expect(request("/y", undefined, fetcher)).resolves.toBeUndefined()
    expect(fetcher).toHaveBeenCalledWith("/api/x", undefined)
  })

  it("converte o envelope de erro em ApiError", async () => {
    const fetcher = vi.fn().mockResolvedValue(jsonResponse(409, { error: { code: "session_exists", message: "já existe" } }))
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

describe("createRelayApi", () => {
  it("lista sandboxes", async () => {
    const fetcher = vi.fn().mockResolvedValue(jsonResponse(200, { items: [{ id: "sbx-api" }] }))
    await expect(createRelayApi(fetcher).listSandboxes()).resolves.toEqual([{ id: "sbx-api" }])
  })

  it("cria sessão com e sem nome", async () => {
    const fetcher = vi.fn().mockImplementation(async () => jsonResponse(201, { name: "s1" }))
    const api = createRelayApi(fetcher)
    await api.createSession("sbx-api", "fix-auth")
    await api.createSession("sbx-api")
    expect(fetcher.mock.calls[0][0]).toBe("/api/v1/sandboxes/sbx-api/sessions")
    expect(fetcher.mock.calls[0][1].body).toBe('{"name":"fix-auth"}')
    expect(fetcher.mock.calls[1][1].body).toBe("{}")
  })

  it("encerra sessão com DELETE", async () => {
    const fetcher = vi.fn().mockResolvedValue(jsonResponse(204))
    await createRelayApi(fetcher).killSession("sbx-api", "fix-auth")
    expect(fetcher).toHaveBeenCalledWith("/api/v1/sandboxes/sbx-api/sessions/fix-auth", { method: "DELETE" })
  })

  it("envia anexo com o nome na query e recusa arquivos grandes", async () => {
    const fetcher = vi.fn().mockImplementation(async () => jsonResponse(201, { path: "/anexos/a.png" }))
    const api = createRelayApi(fetcher)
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

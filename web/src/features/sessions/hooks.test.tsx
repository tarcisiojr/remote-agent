import type { ReactNode } from "react"
import { QueryClient, QueryClientProvider } from "@tanstack/react-query"
import { act, renderHook, waitFor } from "@testing-library/react"
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"

import { api } from "@/lib/api"
import { useNow, useSeen, useSessionViews } from "./hooks"
import { OWNER_CAN } from "@/test/render"

function wrapper({ children }: { children: ReactNode }) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  return <QueryClientProvider client={client}>{children}</QueryClientProvider>
}

beforeEach(() => localStorage.clear())
afterEach(() => vi.restoreAllMocks())

describe("useNow", () => {
  it("avança no intervalo pedido", () => {
    vi.useFakeTimers()
    const { result, unmount } = renderHook(() => useNow(1000))
    const first = result.current.getTime()
    act(() => {
      vi.advanceTimersByTime(1000)
    })
    expect(result.current.getTime()).toBeGreaterThan(first)
    unmount()
    vi.useRealTimers()
  })
})

describe("useSeen", () => {
  it("marca sessões como vistas e persiste no navegador", () => {
    const { result } = renderHook(() => useSeen())
    const at = new Date("2026-12-19T12:00:00Z")
    act(() => result.current.mark("sbx-api/fix-auth", at))
    expect(result.current.seen["sbx-api/fix-auth"]).toBe(at.toISOString())
    expect(localStorage.getItem("remote-agents:seen-sessions")).toContain("sbx-api/fix-auth")
  })
})

describe("useSessionViews", () => {
  it("combina os dados do Relay no modelo de exibição", async () => {
    vi.spyOn(api, "listSandboxes").mockResolvedValue([
      {
        id: "sbx-api",
        version: "dev",
        can: OWNER_CAN.sandbox,
        sessions: [
          {
            name: "fix-auth",
            createdAt: new Date().toISOString(),
            lastActivity: new Date().toISOString(),
            attached: 0,
            preview: [],
          },
        ],
      },
    ])
    const { result } = renderHook(() => useSessionViews(), { wrapper })
    await waitFor(() => expect(result.current.sandboxes).toHaveLength(1))
    expect(result.current.sandboxes[0].sessions[0]).toMatchObject({ name: "fix-auth", status: "active" })
    // A primeira observação vira referência para detectar saída nova depois.
    await waitFor(() => expect(localStorage.getItem("remote-agents:seen-sessions")).toContain("sbx-api/fix-auth"))
  })

  it("expõe o erro quando o Relay não responde", async () => {
    vi.spyOn(api, "listSandboxes").mockRejectedValue(new Error("fora do ar"))
    const { result } = renderHook(() => useSessionViews(), { wrapper })
    await waitFor(() => expect(result.current.query.isError).toBe(true))
    expect(result.current.sandboxes).toEqual([])
  })
})

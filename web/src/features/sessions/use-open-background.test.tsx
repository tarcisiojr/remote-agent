import { renderHook } from "@testing-library/react"
import { QueryClient, QueryClientProvider } from "@tanstack/react-query"
import type { ReactNode } from "react"
import { beforeEach, expect, it, vi } from "vitest"

import { useOpenBackground } from "./use-open-background"

const { api, toast } = vi.hoisted(() => ({
  api: { createSession: vi.fn() },
  toast: { error: vi.fn() },
}))
vi.mock("@/lib/api", async (importOriginal) => ({ ...(await importOriginal<object>()), api }))
vi.mock("sonner", () => ({ toast }))

const { ApiError } = await import("@/lib/api")

function setup() {
  const client = new QueryClient()
  const invalidate = vi.spyOn(client, "invalidateQueries")
  const wrapper = ({ children }: { children: ReactNode }) => (
    <QueryClientProvider client={client}>{children}</QueryClientProvider>
  )
  return { open: renderHook(() => useOpenBackground(), { wrapper }).result.current, invalidate }
}

beforeEach(() => vi.clearAllMocks())

it("abre a sessão em segundo plano, mesmo se já estiver aberta", async () => {
  api.createSession
    .mockResolvedValueOnce({ name: "bg" })
    .mockRejectedValueOnce(new ApiError(409, "exists", "já existe"))
  const { open, invalidate } = setup()
  expect(await open("sbx-1", "bg")).toBe(true)
  expect(await open("sbx-1", "bg")).toBe(true)
  expect(invalidate).toHaveBeenCalledTimes(2)
  expect(toast.error).not.toHaveBeenCalled()
})

it("avisa e devolve false quando não consegue abrir", async () => {
  api.createSession.mockRejectedValueOnce(new Error("sem cota")).mockRejectedValueOnce("estranho")
  const { open } = setup()
  expect(await open("sbx-1", "bg")).toBe(false)
  expect(toast.error).toHaveBeenCalledWith("Não foi possível abrir a sessão", { description: "sem cota" })
  expect(await open("sbx-1", "bg")).toBe(false)
  expect(toast.error).toHaveBeenLastCalledWith("Não foi possível abrir a sessão", { description: undefined })
})

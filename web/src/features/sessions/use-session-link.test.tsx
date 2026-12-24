import { act, renderHook } from "@testing-library/react"
import { beforeEach, expect, it, vi } from "vitest"

import { rememberLink } from "@/lib/session-link"
import { OWNER_CAN } from "@/test/render"
import { toSandboxViews } from "./model"
import { useSessionLink } from "./use-session-link"

const toast = vi.hoisted(() => ({ info: vi.fn(), error: vi.fn() }))
vi.mock("sonner", () => ({ toast }))

const onWatch = vi.fn()
const onReceive = vi.fn()
const onDivided = vi.fn()
const session = (name: string) => ({ name, lastActivity: "2026-01-01T00:00:00Z", attached: 0 })
const sandboxes = toSandboxViews(
  [
    { id: "sbx-1", can: OWNER_CAN.sandbox, sessions: [session("a"), session("b")] },
    { id: "sbx-2", can: OWNER_CAN.sandbox, sessions: [] },
    { id: "sbx-3", title: "Relatório", ownerName: "Bia", can: ["sandbox:view"], sessions: [] },
  ] as never,
  {},
  new Date()
)

beforeEach(() => {
  sessionStorage.clear()
  window.history.replaceState(null, "", "/")
  vi.clearAllMocks()
})

function open(hash: string) {
  rememberLink(hash)
  const onOpen = vi.fn()
  const props = { sandboxes, focused: null, onOpen, onWatch, onReceive, onDivided }
  const view = renderHook((p: { ready: boolean }) => useSessionLink({ ...props, ...p }), {
    initialProps: { ready: false },
  })
  expect(onOpen).not.toHaveBeenCalled()
  view.rerender({ ready: true })
  return onOpen
}

it("abre a sessão pedida, ou a primeira da sandbox", () => {
  expect(open("#/sandbox/sbx-1/b").mock.calls[0][0].name).toBe("b")
  expect(open("#/sandbox/sbx-1").mock.calls[0][0].name).toBe("a")
})

it("explica quando não há o que abrir", () => {
  expect(open("#/sandbox/sbx-2")).not.toHaveBeenCalled()
  expect(toast.info).toHaveBeenCalledOnce()
  expect(open("#/sandbox/sbx-9")).not.toHaveBeenCalled()
  expect(toast.error).toHaveBeenCalledOnce()
})

it("diz que só o dono abre a sandbox de outra pessoa", () => {
  expect(open("#/sandbox/sbx-3/a")).not.toHaveBeenCalled()
  expect(toast.info).toHaveBeenCalledWith("Só Bia abre Relatório", expect.anything())
})

it("segue um endereço novo e mostra o da sessão em foco", () => {
  const onOpen = open("")
  act(() => {
    window.history.replaceState(null, "", "#/sandbox/sbx-1/b")
    window.dispatchEvent(new HashChangeEvent("hashchange"))
  })
  expect(onOpen).toHaveBeenCalledOnce()
  const { rerender } = renderHook(
    ({ focused }: { focused: { sandboxId: string; name: string } | null }) =>
      useSessionLink({ ready: true, sandboxes, focused, onOpen, onWatch, onReceive, onDivided }),
    { initialProps: { focused: { sandboxId: "sbx-1", name: "a" } as { sandboxId: string; name: string } | null } }
  )
  expect(window.location.hash).toBe("#/sandbox/sbx-1/a")
  rerender({ focused: null })
  expect(window.location.hash).toBe("")
})

it("abre a tarefa dividida do endereço", () => {
  expect(open("#/dividida/spl-abc123")).not.toHaveBeenCalled()
  expect(onDivided).toHaveBeenCalledExactlyOnceWith("spl-abc123")
})

it("abre o convite do endereço, mesmo sem nenhuma sandbox", () => {
  expect(open("#/compartilhada/shrabc123")).not.toHaveBeenCalled()
  expect(onWatch).toHaveBeenCalledExactlyOnceWith("shrabc123")
  expect(toast.error).not.toHaveBeenCalled()
})

it("abre o trabalho oferecido do endereço", () => {
  expect(open("#/recebida/hof-abc123")).not.toHaveBeenCalled()
  expect(onReceive).toHaveBeenCalledExactlyOnceWith("hof-abc123")
  expect(toast.error).not.toHaveBeenCalled()
})

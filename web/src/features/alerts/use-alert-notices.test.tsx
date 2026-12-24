import { act, renderHook } from "@testing-library/react"
import { beforeEach, describe, expect, it, vi } from "vitest"

import type { SessionView } from "@/features/sessions/model"
import type { AlertKind } from "@/lib/session-alert"
import { useAlertNotices, useBrowserNotices } from "./use-alert-notices"

const toast = vi.hoisted(() => vi.fn())
vi.mock("sonner", () => ({ toast }))
vi.mock("@/features/auth/use-product-name", () => ({ useProductName: () => "Plataforma" }))

function session(name: string, kind?: AlertKind): SessionView {
  const at = new Date("2026-12-20T12:00:00Z")
  return {
    key: `sbx/${name}`,
    sandboxId: "sbx",
    sandboxLabel: "Título",
    name,
    label: name,
    background: false,
    lastActivity: at,
    status: "idle",
    preview: [],
    attached: 0,
    unseen: false,
    recording: false,
    alert: kind && { kind, text: "texto", at, waiting: kind !== "done" },
  }
}

function run(first: SessionView[], browser = false) {
  const onOpen = vi.fn()
  const hook = renderHook(
    (sessions: SessionView[]) => useAlertNotices(sessions, { ready: true, focusedKey: "sbx/foco", browser, onOpen }),
    { initialProps: first }
  )
  return { ...hook, onOpen }
}

describe("useAlertNotices", () => {
  beforeEach(() => {
    toast.mockClear()
    vi.unstubAllGlobals()
    vi.restoreAllMocks()
  })

  it("a sugestão avisa uma vez, mesmo com a sessão ativa, e a da sessão em foco fica com o cabeçalho", () => {
    const suggested = (name: string, minute = 0): SessionView => ({
      ...session(name),
      lastActivity: new Date(Date.UTC(2026, 11, 20, 12, minute)),
      alert: { kind: "suggestion", text: "Uma sugestão espera a sua resposta.", waiting: true },
    })
    vi.spyOn(document, "hidden", "get").mockReturnValue(true)
    const { rerender } = run([])
    rerender([suggested("foco"), suggested("b")])
    rerender([suggested("foco", 1), suggested("b", 1)])
    expect(toast.mock.calls.map(([title]) => title)).toEqual(["b: sugestão para ler"])
    expect(document.title).toBe("(2) Plataforma")
  })

  it("avisa só do que é novo, uma vez", () => {
    const { rerender, onOpen } = run([session("a", "approval"), session("b")])
    expect(toast).not.toHaveBeenCalled()
    expect(document.title).toBe("(1) Plataforma")
    rerender([session("a", "approval"), session("b", "question")])
    rerender([session("a", "approval"), session("b", "question")])
    expect(toast).toHaveBeenCalledTimes(1)
    expect(toast.mock.calls[0][0]).toBe("b: fez uma pergunta")
    toast.mock.calls[0][1].action.onClick()
    expect(onOpen).toHaveBeenCalledWith(expect.objectContaining({ name: "b" }))
    rerender([])
    expect(document.title).toBe("Plataforma")
  })

  it("não interrompe por um fim de trabalho nem pela sessão em foco", () => {
    const { rerender } = run([])
    rerender([session("a", "done"), session("foco", "plan")])
    expect(toast).not.toHaveBeenCalled()
  })

  it("com a aba em segundo plano, avisa pelo sistema e abre a sessão ao clicar", () => {
    vi.spyOn(document, "hidden", "get").mockReturnValue(true)
    const created: { title: string; onclick?: () => void; close: () => void }[] = []
    vi.stubGlobal(
      "Notification",
      class {
        onclick?: () => void
        close = vi.fn()
        title: string
        constructor(title: string) {
          this.title = title
          created.push(this)
        }
      }
    )
    const { rerender, onOpen } = run([], true)
    rerender([session("a", "done")])
    expect(created.map((n) => n.title)).toEqual(["a: terminou"])
    vi.spyOn(window, "focus").mockImplementation(() => {})
    created[0].onclick?.()
    expect(onOpen).toHaveBeenCalled()
    expect(toast).not.toHaveBeenCalled()
  })

  it("sem suporte a notificações do sistema, avisa na página", () => {
    vi.spyOn(document, "hidden", "get").mockReturnValue(true)
    vi.stubGlobal(
      "Notification",
      class {
        constructor() {
          throw new TypeError("Illegal constructor")
        }
      }
    )
    const { rerender } = run([], true)
    rerender([session("foco", "approval")])
    expect(toast).toHaveBeenCalledTimes(1)
  })
})

describe("useBrowserNotices", () => {
  beforeEach(() => {
    localStorage.clear()
    vi.unstubAllGlobals()
  })

  const stubPermission = (initial: NotificationPermission, answer: NotificationPermission) => {
    const state = { permission: initial, requestPermission: vi.fn(async () => (state.permission = answer)) }
    vi.stubGlobal("Notification", state)
    return state
  }

  it("pede a permissão ao ligar e lembra a escolha", async () => {
    stubPermission("default", "granted")
    const { result } = renderHook(() => useBrowserNotices())
    expect(result.current).toMatchObject({ supported: true, enabled: false, blocked: false })
    await act(() => result.current.setEnabled(true))
    expect(result.current.enabled).toBe(true)
    expect(renderHook(() => useBrowserNotices()).result.current.enabled).toBe(true)
    await act(() => result.current.setEnabled(false))
    expect(result.current.enabled).toBe(false)
  })

  it("informa o bloqueio do navegador", async () => {
    stubPermission("default", "denied")
    const { result } = renderHook(() => useBrowserNotices())
    await act(() => result.current.setEnabled(true))
    expect(result.current).toMatchObject({ enabled: false, blocked: true })
  })
})

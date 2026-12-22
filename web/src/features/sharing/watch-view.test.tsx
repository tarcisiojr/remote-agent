import { act, screen, waitFor } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { afterEach, beforeEach, expect, it, vi } from "vitest"

import type { SharedSession } from "@/lib/api"
import type { WatchHandlers } from "@/lib/terminal-transport"
import { renderWithQuery } from "@/test/render"
import { SharedWithMe } from "./shared-with-me"
import { WatchView } from "./watch-view"

const { api, terms } = vi.hoisted(() => ({
  api: { listSharedSessions: vi.fn(), listSuggestions: vi.fn() },
  terms: [] as Record<string, unknown>[],
}))
vi.mock("@/lib/api", async (importOriginal) => ({ ...(await importOriginal<object>()), api }))
vi.mock("@xterm/xterm", () => ({
  Terminal: class {
    cols = 80
    rows = 24
    textarea = document.createElement("textarea")
    onData = vi.fn()
    focus = vi.fn()
    blur = vi.fn()
    write = vi.fn()
    reset = vi.fn()
    dispose = vi.fn()
    keys?: () => boolean
    options: Record<string, unknown>
    constructor(options: Record<string, unknown>) {
      this.options = { ...options }
      terms.push(this as never)
    }
    attachCustomKeyEventHandler(fn: () => boolean) {
      this.keys = fn
    }
    resize(cols: number, rows: number) {
      Object.assign(this, { cols, rows })
    }
    open(host: HTMLElement) {
      const el = document.createElement("div")
      el.className = "xterm-screen"
      Object.defineProperty(el, "clientWidth", { get: () => this.cols * 8 })
      Object.defineProperty(el, "clientHeight", { get: () => this.rows * 16 })
      host.append(el)
    }
  },
}))

const now = new Date(2026, 11, 22, 14, 0)
const received: SharedSession = {
  id: "shr1",
  sandboxTitle: "Loja",
  session: "fix",
  ownerName: "Ana",
  expiresAt: new Date(2026, 11, 22, 16, 0).toISOString(),
  canSuggest: false,
}
let opened: { handlers: WatchHandlers; close: ReturnType<typeof vi.fn> }[] = []
const connect = vi.fn((_id: string, handlers: WatchHandlers) => {
  const close = vi.fn()
  opened.push({ handlers, close })
  return close
})

beforeEach(() => {
  opened = []
  terms.length = 0
  vi.clearAllMocks()
  api.listSharedSessions.mockResolvedValue([received])
  Object.defineProperty(document, "fonts", { configurable: true, value: { load: () => Promise.resolve([]) } })
  vi.spyOn(HTMLElement.prototype, "clientWidth", "get").mockReturnValue(960)
  vi.spyOn(HTMLElement.prototype, "clientHeight", "get").mockReturnValue(4000)
  vi.stubGlobal(
    "ResizeObserver",
    class {
      observe() {}
      disconnect() {}
    }
  )
})
afterEach(() => {
  vi.restoreAllMocks()
  vi.unstubAllGlobals()
  vi.useRealTimers()
})

async function watch() {
  const onLeave = vi.fn()
  const view = renderWithQuery(<WatchView shareId="shr1" now={now} connect={connect} onLeave={onLeave} />)
  await waitFor(() => expect(opened).toHaveLength(1))
  return { ...view, onLeave }
}

it("mostra de quem é, usa o tamanho do dono e não tem por onde digitar", async () => {
  const { unmount } = await watch()
  expect(await screen.findByText("Você está acompanhando a sessão de Ana. Só leitura, até 16:00.")).toBeTruthy()
  const [term] = terms as unknown as {
    cols: number
    rows: number
    options: Record<string, unknown>
    keys: () => boolean
    onData: unknown
    write: unknown
    textarea: HTMLTextAreaElement
  }[]
  act(() => opened[0].handlers.onSize({ cols: 100, rows: 30 }))
  expect([term.cols, term.rows]).toEqual([100, 30])
  expect(term.options.fontSize).toBe(15.5)
  act(() => opened[0].handlers.onOutput(new Uint8Array([104, 105])))
  expect(term.write).toHaveBeenCalled()
  expect(screen.queryByText("Conectando…")).toBeNull()
  expect(term.options.disableStdin).toBe(true)
  expect(screen.queryByRole("textbox", { name: /Sugerir/ })).toBeNull()
  expect(term.keys()).toBe(false)
  expect(term.onData).not.toHaveBeenCalled()
  expect(term.textarea.tabIndex).toBe(-1)
  expect(screen.getByRole("region", { name: "Tela da sessão, só para ver" })).toHaveAttribute("tabindex", "0")
  unmount()
  expect(opened[0].close).toHaveBeenCalledOnce()
})

it.each([
  [4403, "Seu acesso acabou"],
  [4404, "A sessão acabou"],
  [4409, "Esta sessão não pode ser acompanhada"],
])("fechada com %i, diz o motivo e não reconecta", async (code, title) => {
  const { onLeave } = await watch()
  vi.useFakeTimers({ shouldAdvanceTime: true })
  act(() => opened[0].handlers.onClose(code, "Quem compartilhou encerrou o acesso."))
  expect(screen.getByText(title)).toBeTruthy()
  expect(screen.getByText("Quem compartilhou encerrou o acesso.")).toBeTruthy()
  await act(() => vi.advanceTimersByTimeAsync(20_000))
  expect(opened).toHaveLength(1)
  await userEvent.click(screen.getByRole("button", { name: "Ir para a visão geral" }))
  expect(onLeave).toHaveBeenCalledOnce()
})

it("sem lugar, diz o motivo e só tenta de novo quando a pessoa pede", async () => {
  await watch()
  vi.useFakeTimers({ shouldAdvanceTime: true })
  act(() => opened[0].handlers.onClose(4429, "Você já acompanha esta sessão em 3 janelas. Feche uma delas."))
  expect(screen.getByText("Não dá para abrir mais uma tela")).toBeTruthy()
  await act(() => vi.advanceTimersByTimeAsync(20_000))
  expect(opened).toHaveLength(1)
  await userEvent.click(screen.getByRole("button", { name: "Tentar de novo" }))
  await waitFor(() => expect(opened).toHaveLength(2))
})

it("a conexão que cai volta sozinha enquanto o convite valer", async () => {
  await watch()
  vi.useFakeTimers({ shouldAdvanceTime: true })
  act(() => opened[0].handlers.onClose(1013, "A conexão com a sandbox caiu."))
  expect(screen.getByText("A conexão caiu. Tentando de novo…")).toBeTruthy()
  // Sem conseguir perguntar, tenta assim mesmo.
  api.listSharedSessions.mockRejectedValue(new Error("fora"))
  await act(() => vi.advanceTimersByTimeAsync(1_100))
  expect(opened).toHaveLength(2)
  api.listSharedSessions.mockResolvedValue([])
  act(() => opened[1].handlers.onClose(1006, ""))
  await act(() => vi.advanceTimersByTimeAsync(2_100))
  expect(opened).toHaveLength(2)
  expect(screen.getByText("Esta sessão não está compartilhada com você")).toBeTruthy()
})

it("a barra lateral lista o que foi compartilhado, ou nada", async () => {
  const onSelect = vi.fn()
  const { unmount } = renderWithQuery(<SharedWithMe now={now} selected="shr1" onSelect={onSelect} />)
  const row = await screen.findByRole("button", { name: /Loja/ })
  expect(row).toHaveTextContent("Ana, até 16:00")
  expect(row).toHaveAttribute("aria-current", "true")
  await userEvent.click(row)
  expect(onSelect).toHaveBeenCalledWith("shr1")
  unmount()
  api.listSharedSessions.mockResolvedValue([])
  renderWithQuery(<SharedWithMe now={now} selected={null} onSelect={onSelect} />)
  await waitFor(() => expect(api.listSharedSessions).toHaveBeenCalledTimes(2))
  expect(screen.queryByText("Compartilhadas comigo")).toBeNull()
})

it("com um convite para sugerir, diz isso e mostra o campo", async () => {
  api.listSuggestions.mockResolvedValue([])
  api.listSharedSessions.mockResolvedValue([{ ...received, canSuggest: true }])
  await watch()
  expect(await screen.findByText("Você está acompanhando a sessão de Ana. Pode ver e sugerir, até 16:00.")).toBeTruthy()
  expect(screen.getByRole("textbox", { name: "Sugerir um texto para o agente" })).toBeTruthy()
})

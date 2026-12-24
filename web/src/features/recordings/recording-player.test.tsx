import { act, fireEvent, screen, waitFor } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { afterEach, beforeEach, expect, it, vi } from "vitest"

import { renderWithQuery } from "@/test/render"
import { RecordingPlayer } from "./recording-player"

const { api, terms } = vi.hoisted(() => ({
  api: { getRecordingContent: vi.fn() },
  terms: [] as {
    options: Record<string, unknown>
    written: string
    size: string
    keys?: () => boolean
    textarea: HTMLTextAreaElement
    dispose: () => void
  }[],
}))
vi.mock("@/lib/api", () => ({ api }))
vi.mock("@xterm/xterm", () => ({
  Terminal: class {
    cols = 80
    rows = 24
    written = ""
    size = ""
    textarea = document.createElement("textarea")
    dispose = vi.fn()
    open = vi.fn()
    keys?: () => boolean
    options: Record<string, unknown>
    constructor(options: Record<string, unknown>) {
      this.options = { ...options }
      terms.push(this)
    }
    attachCustomKeyEventHandler(fn: () => boolean) {
      this.keys = fn
    }
    reset() {
      this.written = ""
    }
    resize(cols: number, rows: number) {
      this.size = `${cols}x${rows}`
    }
    write(data: string, done: () => void) {
      this.written += data
      done()
    }
  },
}))

let frames: FrameRequestCallback[] = []
const frame = (at: number) => act(() => frames.splice(0).forEach((f) => f(at)))

beforeEach(() => {
  terms.length = 0
  frames = []
  api.getRecordingContent.mockResolvedValue(
    ['{"version":2,"width":100,"height":30}', '[0,"o","um "]', '[1,"o","dois "]', '[61,"o","três"]', ""].join("\n")
  )
  Object.defineProperty(document, "fonts", { configurable: true, value: { load: () => Promise.resolve([]) } })
  vi.stubGlobal("requestAnimationFrame", (f: FrameRequestCallback) => frames.push(f))
  vi.stubGlobal("cancelAnimationFrame", () => (frames = []))
  vi.stubGlobal(
    "ResizeObserver",
    class {
      observe() {}
      unobserve() {}
      disconnect() {}
    }
  )
})
afterEach(() => {
  vi.resetAllMocks()
  vi.unstubAllGlobals()
})

const slider = () => screen.getByRole("slider", { name: "Posição na gravação" })

it("abre parada, no tamanho gravado, e não aceita digitar", async () => {
  const { unmount } = renderWithQuery(<RecordingPlayer id="rec-1" />)
  await waitFor(() => expect(terms[0]?.written).toBe("um "))
  const [term] = terms
  expect(term.size).toBe("100x30")
  expect(term.options.disableStdin).toBe(true)
  expect(term.keys?.()).toBe(false)
  expect(term.textarea.tabIndex).toBe(-1)
  expect(slider()).toHaveAttribute("aria-valuetext", "0:00 de 0:02")
  unmount()
  expect(term.dispose).toHaveBeenCalled()
})

it("toca, pausa e muda de ponto pelo teclado", async () => {
  renderWithQuery(<RecordingPlayer id="rec-1" />)
  await waitFor(() => expect(terms[0]?.written).toBe("um "))
  await userEvent.click(screen.getByRole("button", { name: "Tocar" }))
  frame(1000)
  frame(2000)
  await waitFor(() => expect(terms[0].written).toBe("um dois "))
  await userEvent.click(screen.getByRole("button", { name: "Pausar" }))
  frame(9000)
  expect(terms[0].written).toBe("um dois ")
  fireEvent.keyDown(slider(), { key: "ArrowRight" })
  await waitFor(() => expect(terms[0].written).toBe("um dois três"))
  expect(screen.getByRole("button", { name: "Tocar de novo" })).toBeTruthy()
  fireEvent.keyDown(slider(), { key: "ArrowLeft" })
  await waitFor(() => expect(terms[0].written).toBe("um "))
})

it("mostra o tempo parado quando a pessoa quer", async () => {
  renderWithQuery(<RecordingPlayer id="rec-1" />)
  await waitFor(() => expect(terms[0]?.written).toBe("um "))
  await userEvent.click(screen.getByRole("switch", { name: "Pular o tempo parado" }))
  expect(slider()).toHaveAttribute("aria-valuetext", "0:00 de 1:01")
})

it("diz quando não consegue abrir, sem tentar de novo sozinho", async () => {
  api.getRecordingContent.mockRejectedValue(new Error("a gravação venceu"))
  renderWithQuery(<RecordingPlayer id="rec-1" />)
  expect(await screen.findByText(/Não foi possível carregar a gravação: a gravação venceu/)).toBeTruthy()
  expect(api.getRecordingContent).toHaveBeenCalledOnce()
})

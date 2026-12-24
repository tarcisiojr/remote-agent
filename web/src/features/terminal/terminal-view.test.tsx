import { createRef } from "react"
import { act, render, screen, waitFor } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { afterEach, beforeEach, expect, it, vi } from "vitest"

import { makeSession } from "@/test/session"
import type { TerminalTarget, TransportFactory, TransportHandlers } from "@/lib/terminal-transport"
import { FocusView, MISSING_GRACE_MS, type FocusHandle } from "./focus-view"
import { renderWithQuery } from "@/test/render"
import { TerminalView, type TerminalHandle } from "./terminal-view"

const { toast, terms, touch, scrollTargets, upload } = vi.hoisted(() => ({
  upload: vi.fn(),
  toast: { success: vi.fn(), error: vi.fn() },
  terms: [] as FakeTerminal[],
  touch: { value: false },
  scrollTargets: [] as { rowHeight(): number; scroll(lines: number, at: { x: number; y: number }): void }[],
}))
vi.mock("sonner", () => ({ toast }))
vi.mock("./use-attachments", () => ({ useAttachments: () => upload }))
vi.mock("@/hooks/use-touch", () => ({ useIsTouch: () => touch.value }))
vi.mock("./touch-scroll", () => ({
  attachTouchScroll: (_el: HTMLElement, target: (typeof scrollTargets)[number]) => {
    scrollTargets.push(target)
    return () => {}
  },
}))
vi.mock("@xterm/addon-fit", () => ({
  FitAddon: class {
    fit = vi.fn()
  },
}))
vi.mock("@xterm/xterm", () => ({
  Terminal: class {
    constructor() {
      return new FakeTerminal()
    }
  },
}))

/** Terminal falso: o xterm de verdade precisa de canvas, que o jsdom não tem. */
class FakeTerminal {
  cols = 80
  rows = 2
  lines = ["", ""]
  options: Record<string, unknown> = {}
  modes = { mouseTrackingMode: "none" }
  element = document.createElement("div")
  buffer = {
    active: {
      viewportY: 0,
      type: "normal",
      getLine: (i: number) => ({ translateToString: () => this.lines[i] ?? "" }),
    },
  }
  osc?: (payload: string) => boolean
  linkProvider?: {
    provideLinks(line: number, cb: (links: { text: string; activate(e: unknown, url: string): void }[]) => void): void
  }
  writeParsed?: () => void
  data?: (d: string) => void
  resize?: (s: { cols: number; rows: number }) => void
  parser = { registerOscHandler: (_code: number, fn: (payload: string) => boolean) => (this.osc = fn) }
  registerLinkProvider = (p: FakeTerminal["linkProvider"]) => (this.linkProvider = p)
  onWriteParsed = (fn: () => void) => (this.writeParsed = fn)
  onData = (fn: (d: string) => void) => (this.data = fn)
  onResize = (fn: (s: { cols: number; rows: number }) => void) => (this.resize = fn)
  loadAddon = vi.fn()
  open = vi.fn()
  write = vi.fn()
  paste = vi.fn((text: string) => this.data?.(text))
  focus = vi.fn()
  dispose = vi.fn()
  scrollLines = vi.fn()
  constructor() {
    terms.push(this)
  }
}

interface Fake {
  target: TerminalTarget
  handlers: TransportHandlers
  send: ReturnType<typeof vi.fn>
  resize: ReturnType<typeof vi.fn>
  close: ReturnType<typeof vi.fn>
}

function fakeFactory() {
  const opened: Fake[] = []
  const factory: TransportFactory = (target, handlers) => {
    const t = { target, handlers, send: vi.fn(() => true), resize: vi.fn(), close: vi.fn() }
    opened.push(t)
    return t
  }
  return { factory, opened }
}

beforeEach(() => {
  terms.length = 0
  scrollTargets.length = 0
  touch.value = false
  vi.clearAllMocks()
  Object.defineProperty(document, "fonts", { configurable: true, value: { load: () => Promise.resolve([]) } })
  vi.stubGlobal(
    "ResizeObserver",
    class {
      observe() {}
      disconnect() {}
    }
  )
})

afterEach(() => {
  vi.useRealTimers()
  vi.unstubAllGlobals()
  vi.restoreAllMocks() // o matchMedia do toque, que mudaria os testes seguintes
})

async function mount() {
  const { factory, opened } = fakeFactory()
  const ref = createRef<TerminalHandle>()
  const view = render(<TerminalView ref={ref} sandboxId="sbx-1" session="fix" transportFactory={factory} />)
  await waitFor(() => expect(opened).toHaveLength(1))
  return { view, ref, opened, term: terms[0] }
}

it("liga o terminal à sessão e repassa teclas, colagens e tamanho", async () => {
  const { ref, opened, term } = await mount()
  expect(screen.getByText("Conectando ao terminal…")).toBeTruthy()
  act(() => opened[0].handlers.onOpen())
  expect(screen.queryByRole("status")).toBeNull()
  expect(term.focus).toHaveBeenCalled()

  opened[0].handlers.onOutput("olá")
  expect(term.write).toHaveBeenCalledWith("olá")
  term.data!("ls\r")
  term.resize!({ cols: 100, rows: 30 })
  expect(opened[0].send).toHaveBeenCalledWith("ls\r")
  expect(opened[0].resize).toHaveBeenCalledWith(100, 30)

  ref.current!.type("abc")
  ref.current!.key("\x03")
  ref.current!.paste("colado")
  ref.current!.focus()
  expect(opened[0].send).toHaveBeenCalledWith("abc")
  expect(opened[0].send).toHaveBeenCalledWith("\x03")
  expect(term.paste).toHaveBeenCalledWith("colado")
  vi.useFakeTimers()
  expect(ref.current!.submit("rode")).toBe(true)
  vi.advanceTimersByTime(200)
  expect(opened[0].send).toHaveBeenLastCalledWith("\r")
})

it("guarda a digitação só na primeira conexão, e diz quando não guarda", async () => {
  const notice = /O que for digitado até lá não será enviado/
  const { opened } = await mount()
  expect(opened[0].target.holdInput).toBe(true)
  expect(screen.queryByText(notice)).toBeNull()
  act(() => opened[0].handlers.onInputDiscarded())
  expect(screen.getByText(/Conectando ao terminal….*não será enviado/)).toBeTruthy()

  act(() => opened[0].handlers.onClose(1006, "", false))
  expect(screen.getByText(/Conexão perdida.*não será enviado/)).toBeTruthy()
  await waitFor(() => expect(opened).toHaveLength(2))
  expect(opened[1].target.holdInput).toBe(false)
  expect(screen.getByText(notice)).toBeTruthy()
  act(() => opened[1].handlers.onOpen())
  expect(screen.queryByRole("status")).toBeNull()
})

it("não confirma com Enter um texto recusado, nem em outra conexão", async () => {
  const { ref, opened } = await mount()
  opened[0].send.mockReturnValue(false)
  vi.useFakeTimers()
  expect(ref.current!.submit("rode")).toBe(false)
  vi.advanceTimersByTime(200)
  expect(opened[0].send).not.toHaveBeenCalledWith("\r")

  // Aceito, mas a conexão cai antes do Enter: ele não passa para a seguinte.
  opened[0].send.mockReturnValue(true)
  vi.useRealTimers()
  expect(ref.current!.submit("rode")).toBe(true)
  act(() => opened[0].handlers.onClose(1006, "", false))
  await userEvent.click(screen.getByRole("button", { name: "Reconectar agora" }))
  await waitFor(() => expect(opened).toHaveLength(2))
  await waitFor(() => expect(opened[0].send).toHaveBeenLastCalledWith("\r"))
  expect(opened[1].send).not.toHaveBeenCalled()
})

it("mostra o pedido de login, os links e copia do agente", async () => {
  userEvent.setup()
  const { ref, term } = await mount()
  term.lines = ["abra https://claude.ai/oauth/authorize?c=1", "e também https://exemplo.com/docs"]
  expect(ref.current!.links()).toEqual(["https://exemplo.com/docs", "https://claude.ai/oauth/authorize?c=1"])
  act(() => term.writeParsed!())
  expect(await screen.findByText("claude.ai")).toBeTruthy()

  const open = vi.spyOn(window, "open").mockReturnValue(null)
  term.linkProvider!.provideLinks(1, (links) => {
    expect(links[0].text).toBe("https://claude.ai/oauth/authorize?c=1")
    links[0].activate(null, links[0].text)
  })
  expect(open).toHaveBeenCalledWith("https://claude.ai/oauth/authorize?c=1", "_blank", "noopener,noreferrer")

  expect(term.osc!(`c;${btoa("copiado")}`)).toBe(true)
  await waitFor(() => expect(toast.success).toHaveBeenCalledWith("Copiado do terminal"))
  expect(await navigator.clipboard.readText()).toBe("copiado")
  term.osc!("c;?")
  vi.spyOn(navigator.clipboard, "writeText").mockRejectedValueOnce(new Error("negado"))
  term.osc!(`c;${btoa("x")}`)
  await waitFor(() => expect(toast.error).toHaveBeenCalled())
})

it("rola o histórico, ou manda a roda ao agente que pediu o mouse", async () => {
  const { term } = await mount()
  const target = scrollTargets[0]
  expect(target.rowHeight()).toBe(0)
  target.scroll(3, { x: 1, y: 1 })
  expect(term.scrollLines).toHaveBeenCalledWith(3)
  const wheel = vi.fn()
  term.element.addEventListener("wheel", wheel)
  term.modes.mouseTrackingMode = "any"
  target.scroll(-2, { x: 1, y: 1 })
  expect(wheel).toHaveBeenCalledTimes(2)
  term.modes.mouseTrackingMode = "none"
  term.buffer.active.type = "alternate"
  target.scroll(1, { x: 1, y: 1 })
  expect(term.scrollLines).toHaveBeenCalledTimes(1)
})

it("reconecta sozinho, sob pedido, e reabre o terminal fechado", async () => {
  const { opened, view } = await mount()
  act(() => opened[0].handlers.onClose(1006, "", false))
  expect(screen.getByText(/Tentando de novo em 1 s/)).toBeTruthy()
  await userEvent.click(screen.getByRole("button", { name: "Reconectar agora" }))
  await waitFor(() => expect(opened).toHaveLength(2))
  expect(opened[1].target.holdInput).toBe(false)
  expect(opened[0].close).toHaveBeenCalled()

  act(() => opened[1].handlers.onClose(1013, "", false))
  expect(screen.getByText(/Tentando de novo em 2 s/)).toBeTruthy()
  await waitFor(() => expect(opened).toHaveLength(3))

  act(() => opened[2].handlers.onClose(1000, "", false))
  expect(screen.getByText("O terminal foi fechado.")).toBeTruthy()
  await userEvent.click(screen.getByRole("button", { name: "Abrir de novo" }))
  await waitFor(() => expect(opened).toHaveLength(4))
  view.unmount()
  opened[3].handlers.onClose(1006, "", false)
  expect(terms.at(-1)!.dispose).toHaveBeenCalled()
})

it("avisa que as últimas teclas podem não ter chegado, até o terminal voltar", async () => {
  const notice = /A última digitação pode não ter chegado/
  const { opened } = await mount()
  act(() => opened[0].handlers.onOpen())
  act(() => opened[0].handlers.onClose(1006, "", true))
  expect(screen.getByText(notice)).toBeTruthy()
  await waitFor(() => expect(opened).toHaveLength(2))

  // Outra tentativa que falha não responde à dúvida.
  act(() => opened[1].handlers.onClose(1006, "", false))
  expect(screen.getByText(notice)).toBeTruthy()
  await userEvent.click(screen.getByRole("button", { name: "Reconectar agora" }))
  await waitFor(() => expect(opened).toHaveLength(3))
  act(() => opened[2].handlers.onOpen())
  act(() => opened[2].handlers.onClose(1006, "", false))
  expect(screen.getByText(/Conexão perdida/)).toBeTruthy()
  expect(screen.queryByText(notice)).toBeNull()
})

it("não tira o foco de um painel aberto enquanto carregava", async () => {
  const panel = document.body.appendChild(document.createElement("div"))
  panel.setAttribute("role", "dialog")
  panel.tabIndex = -1
  panel.focus()
  const { term } = await mount()
  expect(term.focus).not.toHaveBeenCalled()

  // O que está se fechando já não precisa das teclas.
  panel.setAttribute("data-closed", "")
  await mount()
  expect(terms.at(-1)!.focus).toHaveBeenCalled()
  panel.remove()
})

it("segue o tema da página e não abre o teclado no toque", async () => {
  vi.spyOn(window, "matchMedia").mockReturnValue({ matches: true } as MediaQueryList)
  const { ref, term } = await mount()
  expect(term.focus).not.toHaveBeenCalled()
  ref.current!.type("x")
  expect(term.focus).not.toHaveBeenCalled()
  document.documentElement.classList.add("dark")
  await waitFor(() => expect(term.options.theme).toBeTruthy())
  document.documentElement.classList.remove("dark")
})

it("diz quando a sessão não existe mais", () => {
  const { factory } = fakeFactory()
  render(
    <FocusView
      now={new Date()}
      session={null}
      requested={{ sandboxId: "sbx-1", name: "fix" }}
      transportFactory={factory}
    />
  )
  expect(screen.getByText("Sessão encerrada")).toBeTruthy()
})

it("mantém o terminal quando a lista vem sem a sessão por um instante", async () => {
  const { factory, opened } = fakeFactory()
  const screenOf = (name: string, listed: boolean) => (
    <FocusView
      now={new Date()}
      session={listed ? makeSession({ key: `sbx-1/${name}`, name }) : null}
      requested={{ sandboxId: "sbx-1", name }}
      transportFactory={factory}
    />
  )
  const { rerender } = renderWithQuery(screenOf("fix", true))
  await waitFor(() => expect(opened).toHaveLength(1))

  vi.useFakeTimers()
  rerender(screenOf("fix", false))
  act(() => vi.advanceTimersByTime(MISSING_GRACE_MS - 1))
  expect(screen.queryByText("Sessão encerrada")).toBeNull()
  // Voltou: é o mesmo terminal, e a próxima falta conta do começo.
  rerender(screenOf("fix", true))
  rerender(screenOf("fix", false))
  act(() => vi.advanceTimersByTime(MISSING_GRACE_MS - 1))
  expect(opened).toHaveLength(1)
  expect(opened[0].close).not.toHaveBeenCalled()

  act(() => vi.advanceTimersByTime(1))
  expect(screen.getByText("Sessão encerrada")).toBeTruthy()
  expect(opened[0].close).toHaveBeenCalled()
  vi.useRealTimers()

  // Outra sessão pedida não mostra o terminal da anterior.
  rerender(screenOf("fix", true))
  await waitFor(() => expect(opened).toHaveLength(2))
  rerender(screenOf("outra", false))
  expect(screen.getByText("Sessão encerrada")).toBeTruthy()
})

it("anexa arquivos soltos, colados ou escolhidos, e mostra os controles de toque", async () => {
  touch.value = true
  const { factory, opened } = fakeFactory()
  const ref = createRef<FocusHandle>()
  const { container } = renderWithQuery(
    <FocusView
      now={new Date()}
      ref={ref}
      session={makeSession({})}
      requested={{ sandboxId: "sbx-1", name: "fix" }}
      transportFactory={factory}
    />
  )
  await waitFor(() => expect(opened).toHaveLength(1))
  expect(screen.getByRole("toolbar", { name: "Teclas do terminal" })).toBeTruthy()
  const area = container.firstElementChild as HTMLElement
  const file = new File(["x"], "nota.txt", { type: "text/plain" })
  const dataTransfer = { types: ["Files"], files: [file], items: [] }

  const { fireEvent } = await import("@testing-library/react")
  fireEvent.dragEnter(area, { dataTransfer })
  expect(screen.getByText("Solte para anexar em fix")).toBeTruthy()
  fireEvent.dragOver(area, { dataTransfer })
  fireEvent.dragLeave(area, { dataTransfer, relatedTarget: null })
  expect(screen.queryByText("Solte para anexar em fix")).toBeNull()
  fireEvent.dragEnter(area, { dataTransfer })
  fireEvent.drop(area, { dataTransfer })
  expect(screen.queryByText("Solte para anexar em fix")).toBeNull()
  fireEvent.paste(area, { clipboardData: { files: [file], items: [] } })

  const input = container.querySelector('input[type="file"]') as HTMLInputElement
  const click = vi.spyOn(input, "click")
  act(() => ref.current!.attach())
  expect(click).toHaveBeenCalled()
  act(() => ref.current!.focusTerminal())
  expect(terms[0].focus).toHaveBeenCalled()
  await userEvent.upload(input, file)
  expect(upload).toHaveBeenCalledTimes(3)
})

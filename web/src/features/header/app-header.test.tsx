import { act, cleanup, screen, waitFor, within } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { afterEach, beforeEach, expect, it, vi } from "vitest"

import { SidebarProvider } from "@/components/ui/sidebar"
import type { SandboxView } from "@/features/sessions/model"
import { OWNER_CAN, renderWithQuery } from "@/test/render"
import { makeSession } from "@/test/session"
import { AppHeader } from "./app-header"

const { api } = vi.hoisted(() => ({ api: {} as Record<string, unknown> }))
vi.mock("@/lib/api", async (importOriginal) => {
  const original = await importOriginal<typeof import("@/lib/api")>()
  const { createDemoApi } = await import("@/lib/api/demo-api")
  return { ...original, api: Object.assign(api, createDemoApi({ activityRate: 0 })) }
})

let width = 0
let resized = () => {}
/** Muda a largura do cabeçalho, como abrir a barra lateral ou girar o aparelho. */
function resize(to: number) {
  width = to
  act(() => resized())
}

beforeEach(() => {
  vi.spyOn(HTMLElement.prototype, "offsetWidth", "get").mockImplementation(() => width)
  vi.stubGlobal(
    "ResizeObserver",
    class {
      private callback: () => void
      constructor(callback: () => void) {
        this.callback = callback
      }
      // Os painéis também observam tamanhos: aqui só interessa o cabeçalho.
      observe(element: Element) {
        if (element.tagName === "HEADER") {
          resized = this.callback
        }
      }
      unobserve() {}
      disconnect() {}
    }
  )
})
afterEach(() => {
  vi.restoreAllMocks()
  vi.unstubAllGlobals()
})

const now = new Date("2026-12-20T12:00:00Z")
const session = makeSession({ label: "issue-12-corrigir-login" })
const waiting = makeSession({
  key: "sbx-1/outra",
  name: "outra",
  label: "outra",
  alert: { kind: "question", text: "Posso?", at: now, waiting: true },
} as Parameters<typeof makeSession>[0])

function renderHeader(at: number, repoUrl = "https://github.com/acme/api.git") {
  width = at
  const props = {
    onMode: vi.fn(),
    onOpen: vi.fn(),
    onSecret: vi.fn(),
    onAccounts: vi.fn(),
    onMcpLogins: vi.fn(),
    onEnded: vi.fn(),
    onAttach: vi.fn(),
    onTerminal: vi.fn(),
  }
  const sandbox = {
    id: "sbx-1",
    label: "Login",
    repoUrl,
    state: "running",
    connected: true,
    can: OWNER_CAN.sandbox,
    sessions: [session, waiting],
  } as unknown as SandboxView
  renderWithQuery(
    <SidebarProvider>
      <AppHeader
        mode="focus"
        selection={{ sandboxId: "sbx-1", name: "fix" }}
        session={session}
        sandbox={sandbox}
        sessions={[session, waiting]}
        now={now}
        notices={{ supported: false, enabled: false, blocked: false, setEnabled: vi.fn() }}
        {...props}
      />
    </SidebarProvider>
  )
  return props
}

const more = () => screen.getByRole("button", { name: /^Mais ações/ })
const choose = async (name: RegExp) => {
  await userEvent.click(more())
  await userEvent.click(await screen.findByRole("menuitem", { name }))
}

it("no espaço mínimo ficam o título, Encerrar e o menu, que avisa quem espera", async () => {
  renderHeader(320)
  expect(screen.getByRole("button", { name: /^issue-12-corrigir-login: vínculos/ })).toBeTruthy()
  expect(screen.getByRole("button", { name: "Encerrar sessão" })).toBeTruthy()
  expect(more()).toHaveAccessibleName("Mais ações: 1 sessão espera você")
  expect(screen.queryByRole("button", { name: /^(Alertas|Mudanças|Abrir PR)/ })).toBeNull()
  await userEvent.click(more())
  const items = await screen.findAllByRole("menuitem")
  expect(items.map((i) => i.textContent)).toEqual([
    "Alertas 1 sessão espera você",
    "Mudanças",
    "Voltar à visão geral",
    "Anexar arquivo",
    "Abrir PR",
    "Compartilhar",
    "Atalhos de teclado",
  ])
})

it("o editor aparece se a regra deixa, e não vai para o menu com uma máquina conectada", async () => {
  const access = { id: "edt-1", startedAt: now.toISOString(), expiresAt: "2099-01-01T00:00:00Z", connections: 1 }
  const editors = vi.spyOn(api as { getSandboxEditors: () => unknown }, "getSandboxEditors")
  const state = (accesses: unknown[]) => ({
    allowed: { value: true, origin: "organization" },
    seconds: { value: 3600, origin: "installation" },
    limit: 4,
    accesses,
  })
  editors.mockResolvedValue(state([]))
  renderHeader(320)
  await choose(/^Abrir no editor/)
  expect(await screen.findByRole("dialog", { name: "Abrir no editor" })).toBeTruthy()
  cleanup()

  editors.mockResolvedValue(state([access]))
  renderHeader(320)
  expect(await screen.findByRole("button", { name: "Abrir no editor: 1 editor em uso" })).toBeTruthy()
  cleanup()

  editors.mockClear()
  editors.mockResolvedValue({ ...state([]), allowed: { value: false, origin: "installation" } })
  renderHeader(1200)
  await waitFor(() => expect(editors).toHaveBeenCalled())
  expect(screen.queryByRole("button", { name: /^Abrir no editor/ })).toBeNull()
})

it("com espaço, tudo fica à vista e o menu some", () => {
  renderHeader(1200)
  expect(screen.queryByRole("button", { name: /^Mais ações/ })).toBeNull()
  for (const name of [/^Alertas/, /^Mudanças/, /^Abrir PR/, /^Anexar/, /^Atalhos/, "Visão geral"]) {
    expect(screen.getByRole("button", { name })).toBeTruthy()
  }
})

it.each([/^Alertas/, /^Mudanças/, /^Abrir PR/, /^Atalhos/])(
  "%s abre pelo menu, e Esc devolve o foco ao botão dele",
  async (name) => {
    renderHeader(320)
    await choose(name)
    const panel = await screen.findByRole("dialog")
    await waitFor(() => expect(panel.contains(document.activeElement)).toBe(true))
    await userEvent.keyboard("{Escape}")
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull())
    await waitFor(() => expect(more()).toHaveFocus())
  }
)

it("anexar e voltar à visão geral funcionam pelo menu", async () => {
  const props = renderHeader(320)
  await choose(/^Anexar/)
  expect(props.onAttach).toHaveBeenCalledOnce()
  await waitFor(() => expect(more()).toHaveFocus())
  await choose(/visão geral/)
  expect(props.onMode).toHaveBeenCalledWith("overview")
  await waitFor(() => expect(screen.getByRole("button", { name: /barra lateral/ })).toHaveFocus())
})

it("mudar a largura não fecha o painel nem perde o que foi digitado", async () => {
  renderHeader(1200)
  await userEvent.click(screen.getByRole("button", { name: /^Abrir PR/ }))
  await userEvent.type(await screen.findByLabelText("Título"), "Corrige login")
  resize(320)
  expect(more()).toBeTruthy()
  expect(within(screen.getByRole("dialog")).getByLabelText("Título")).toHaveValue("Corrige login")
})

it("sem repositório, não oferece MR", async () => {
  renderHeader(320, "")
  await userEvent.click(more())
  expect(await screen.findByRole("menuitem", { name: "Mudanças" })).toBeTruthy()
  expect(screen.queryByRole("menuitem", { name: /Abrir/ })).toBeNull()
})

it("mostra a marca só com a barra lateral recolhida, e não no celular", async () => {
  let narrow = false
  const listeners = new Set<() => void>()
  const original = window.matchMedia
  vi.spyOn(window, "matchMedia").mockImplementation(
    (query) =>
      ({
        ...original(query),
        matches: narrow && query.includes("max-width"),
        addEventListener: (_: string, listener: () => void) => void listeners.add(listener),
        removeEventListener: (_: string, listener: () => void) => void listeners.delete(listener),
      }) as unknown as MediaQueryList
  )
  renderHeader(1000)
  const brand = () => screen.queryByRole("img", { name: "Remote Agents" })
  expect(brand()).toBeNull()
  await userEvent.click(screen.getByRole("button", { name: "Mostrar ou esconder a barra lateral" }))
  expect(brand()).toBeTruthy()

  // Girar o aparelho com a barra recolhida: o espaço passa a ser do título.
  narrow = true
  act(() => listeners.forEach((listener) => listener()))
  expect(brand()).toBeNull()
})

it("compartilhar abre pelo menu e fica à vista quando alguém está vendo", async () => {
  const { effectiveSharing } = await import("@/lib/sharing")
  const watching = {
    id: "shr1",
    userId: "duda",
    name: "Duda",
    email: "duda@x.com",
    expiresAt: now.toISOString(),
    level: "suggest",
  }
  vi.spyOn(api as { getSessionShares(): Promise<unknown> }, "getSessionShares").mockResolvedValue({
    policy: effectiveSharing({ watch: false }),
    shares: [{ ...watching, watching: true }],
    suggestions: [{ id: "sug1", name: "Duda", text: "Sugestão de Duda: x", createdAt: now.toISOString() }],
  })
  renderHeader(320)
  // As sugestões também não vão para o menu.
  expect(await screen.findByRole("button", { name: "Sugestões (1)" })).toBeTruthy()
  await userEvent.click(await screen.findByRole("button", { name: "Compartilhar: Duda está acompanhando" }))
  expect(await screen.findByRole("dialog", { name: "Compartilhar sessão" })).toBeTruthy()
})

it("com a janela aberta, a regra desligada tira o botão e ainda diz por que o editor acabou", async () => {
  const rule = (value: boolean) => ({
    allowed: { value, origin: "organization" },
    seconds: { value: 28_800, origin: "installation" },
    memoryMb: { value: 2048, origin: "installation" },
    idleSeconds: 900,
  })
  const get = vi.spyOn(api as { getWebEditor(): Promise<unknown> }, "getWebEditor")
  get.mockResolvedValue({ ...rule(true), editor: { id: "wed-1", status: "ready", url: "/open" } })
  vi.spyOn(api as { getSandboxEditors(): Promise<unknown> }, "getSandboxEditors").mockResolvedValue({
    allowed: { value: false, origin: "organization" },
    seconds: { value: 28_800, origin: "installation" },
    accesses: [],
    limit: 5,
  })
  renderHeader(1200)
  await userEvent.click(await screen.findByRole("button", { name: "Abrir no editor: 1 editor em uso" }))
  expect(await screen.findByRole("button", { name: "Encerrar o editor" })).toBeTruthy()
  get.mockResolvedValue({ ...rule(false), editor: { id: "wed-1", status: "ended", reason: "a regra mudou" } })
  const dialog = await screen.findByRole("dialog", { name: "Abrir no editor" })
  await waitFor(
    () => expect(within(dialog).getByRole("status")).toHaveTextContent("O editor foi encerrado: a regra mudou"),
    {
      timeout: 5_000,
    }
  )
  await userEvent.keyboard("{Escape}")
  await waitFor(() => expect(screen.queryByRole("button", { name: /^Abrir no editor/ })).toBeNull())
})

it("proibido e sem convites, não oferece compartilhar", async () => {
  const { effectiveSharing } = await import("@/lib/sharing")
  vi.spyOn(api as { getSessionShares(): Promise<unknown> }, "getSessionShares").mockResolvedValue({
    policy: effectiveSharing({ watch: false }),
    shares: [],
    suggestions: [],
  })
  renderHeader(1200)
  await waitFor(() => expect(screen.queryByRole("button", { name: "Compartilhar" })).toBeNull())
})

it("a conta de código que parou conta no sino e no menu", async () => {
  vi.spyOn(api as { listConnections(): Promise<unknown> }, "listConnections").mockResolvedValue([
    { id: "con-1", name: "Trabalho", provider: "gitlab", baseUrl: "https://git.example.com", reconnect: "restored" },
    { id: "con-2", name: "Pessoal", provider: "github", baseUrl: "https://github.com" },
  ])
  const props = renderHeader(320)
  await waitFor(() => expect(more()).toHaveAccessibleName("Mais ações: 1 sessão e 1 conta de código esperam você"))
  await choose(/^Alertas/)
  await userEvent.click(await screen.findByRole("button", { name: /Trabalho/ }))
  expect(props.onAccounts).toHaveBeenCalledOnce()
})

import { useState } from "react"
import { fireEvent, screen, waitFor, within } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { afterEach, expect, it, vi } from "vitest"

import { SidebarProvider } from "@/components/ui/sidebar"
import { OWNER_CAN, renderWithQuery } from "@/test/render"
import { makeSession } from "@/test/session"
import type { SandboxView } from "./model"
import { SandboxList } from "./sandbox-list"
import { NO_CRITERIA } from "./search"

const { api, toast } = vi.hoisted(() => ({
  api: { killSession: vi.fn(), listConnections: vi.fn().mockResolvedValue([]) },
  toast: { success: vi.fn(), error: vi.fn() },
}))
vi.mock("@/lib/api", async (importOriginal) => ({ ...(await importOriginal<object>()), api }))
vi.mock("sonner", () => ({ toast }))

// Segura o valor adiado, como quando a lista ainda não alcançou a digitação.
const deferred = vi.hoisted(() => ({ held: undefined as unknown }))
vi.mock("react", async (importOriginal) => ({
  ...(await importOriginal<typeof import("react")>()),
  useDeferredValue: (value: unknown) => deferred.held ?? value,
}))
afterEach(() => {
  deferred.held = undefined
})

const now = new Date("2026-12-20T12:00:00Z")

const sandbox = (p: Partial<SandboxView>): SandboxView => ({
  id: "sbx-1",
  title: "Login",
  label: "Login",
  state: "running",
  connected: true,
  saveWip: false,
  ports: [],
  can: OWNER_CAN.sandbox,
  sessions: [],
  ownerId: "ana",
  ...p,
})

const fix = makeSession({ preview: ["Editing token.ts"] })
const question = makeSession({
  key: "sbx-1/q",
  name: "q",
  label: "q",
  alert: { kind: "question", text: "", at: now, waiting: true },
})
const login = sandbox({ sessions: [fix, question] })
const billing = sandbox({
  id: "sbx-2",
  title: "Cobrança",
  label: "Cobrança",
  state: "suspended",
  connected: false,
  ownerId: "beto",
  ownerName: "Beto",
})

const ui = (props: Partial<Parameters<typeof SandboxList>[0]> = {}) => (
  <SidebarProvider>
    <button>terminal</button>
    <SandboxList
      sandboxes={[login, billing]}
      loading={false}
      now={now}
      selectedKey={null}
      onSelect={vi.fn()}
      onCreated={vi.fn()}
      onEnded={vi.fn()}
      reveal={null}
      {...props}
    />
  </SidebarProvider>
)

const field = () => screen.getByRole("searchbox", { name: "Procurar sessões e sandboxes" })
const group = (name: RegExp) => screen.queryByRole("button", { name, expanded: true })
const choose = async (role: "menuitemradio" | "menuitemcheckbox", name: string) => {
  await userEvent.click(screen.getByRole("button", { name: /^Filtros/ }))
  await userEvent.click(await screen.findByRole(role, { name }))
  await waitFor(() => expect(screen.queryByRole("menu")).toBeNull())
}
const status = () => screen.getByRole("status")

it("filtra pela saída, explica o motivo e abre com Enter", async () => {
  const onSelect = vi.fn()
  renderWithQuery(ui({ onSelect }))
  expect(status()).toHaveTextContent("")
  await userEvent.type(field(), "TOKEN")
  expect(status()).toHaveTextContent("1 sessão em 1 sandbox")
  expect(screen.getByTitle("saída: Editing token.ts")).toBeTruthy()
  expect(screen.getByText("token", { selector: "mark" })).toBeTruthy()
  expect(screen.getByText("1 de 2")).toBeTruthy()
  expect(group(/Cobrança/)).toBeNull()
  await userEvent.keyboard("{Enter}")
  expect(onSelect).toHaveBeenCalledWith(fix)
})

it("anda pela lista com as setas e devolve o foco com Esc", async () => {
  renderWithQuery(ui())
  const terminal = screen.getByRole("button", { name: "terminal" })
  terminal.focus()
  await userEvent.click(field())
  await userEvent.keyboard("log{ArrowDown}")
  expect(group(/Login/)).toHaveFocus()
  await userEvent.keyboard("{ArrowDown}")
  expect(screen.getByRole("button", { name: /^ativa\s?fix/ })).toHaveFocus()
  await userEvent.keyboard("{ArrowDown}{ArrowDown}")
  expect(screen.getByRole("button", { name: /^fez uma pergunta/ })).toHaveFocus()
  await userEvent.keyboard("{ArrowUp}{ArrowUp}{ArrowUp}")
  expect(field()).toHaveFocus()
  await userEvent.keyboard("{Escape}")
  expect(terminal).toHaveFocus()
  expect(field()).toHaveValue("")
})

it("sem origem conhecida, Esc só sai do campo; Enter vazio entra na lista", async () => {
  renderWithQuery(ui())
  await userEvent.click(field())
  await userEvent.keyboard("{Escape}")
  expect(document.body).toHaveFocus()
  await userEvent.click(field())
  await userEvent.keyboard("{Enter}")
  expect(group(/Login/)).toHaveFocus()
  await userEvent.keyboard("{Escape}")
  expect(field()).toHaveFocus()
})

it("Enter numa sandbox sem sessão leva até ela, sem retomar", async () => {
  const onSelect = vi.fn()
  renderWithQuery(ui({ onSelect }))
  await userEvent.type(field(), "cobranca{Enter}")
  expect(group(/Cobrança/)).toHaveFocus()
  expect(onSelect).not.toHaveBeenCalled()
})

it("filtra por situação sem mudar o total de quem espera", async () => {
  renderWithQuery(ui())
  const waiting = screen.getByRole("button", { name: "Espera você 1" })
  await choose("menuitemradio", "Suspensas")
  expect(status()).toHaveTextContent(/^1 sandbox$/)
  expect(group(/Login/)).toBeNull()
  expect(waiting).toHaveTextContent("Espera você 1")
  await userEvent.click(waiting)
  expect(status()).toHaveTextContent("1 sessão em 1 sandbox")
  expect(screen.queryByRole("button", { name: /^ativa\s?fix/ })).toBeNull()
  await userEvent.click(waiting)
  expect(group(/Cobrança/)).toBeTruthy()
})

it("oferece 'só as minhas' a quem vê as de outros", async () => {
  const { unmount } = renderWithQuery(ui())
  await choose("menuitemcheckbox", "Só as minhas")
  expect(group(/Cobrança/)).toBeNull()
  await choose("menuitemradio", "Rodando")
  expect(screen.getByRole("button", { name: "Filtros: Rodando, Minhas" })).toHaveTextContent("2 filtros")
  await choose("menuitemradio", "Todas")
  await choose("menuitemcheckbox", "Só as minhas")
  expect(screen.getByRole("button", { name: "Filtros" })).toBeTruthy()
  expect(group(/Cobrança/)).toBeTruthy()
  unmount()
  renderWithQuery(ui({ sandboxes: [login] }))
  await userEvent.click(screen.getByRole("button", { name: "Filtros" }))
  await screen.findByRole("menu")
  expect(screen.queryByRole("menuitemcheckbox")).toBeNull()
})

it("sem resultado, diz o que a busca olha e limpa", async () => {
  renderWithQuery(ui())
  await userEvent.type(field(), "zzz{Enter}")
  expect(status()).toHaveTextContent("Nenhum resultado")
  expect(screen.getByText(/A busca olha título/)).toBeTruthy()
  await userEvent.click(screen.getByRole("button", { name: "Limpar" }))
  expect(field()).toHaveFocus()
  expect(group(/Login/)).toBeTruthy()
})

it("sem sandbox na situação, não fala de palavras", async () => {
  renderWithQuery(ui({ sandboxes: [login] }))
  await choose("menuitemradio", "Suspensas")
  expect(screen.getByText("Nenhuma sandbox nesta situação agora.")).toBeTruthy()
})

it("a busca abre os grupos recolhidos e não esquece quais eram", async () => {
  renderWithQuery(ui())
  await userEvent.click(group(/Login/)!)
  expect(group(/Login/)).toBeNull()
  await userEvent.type(field(), "token")
  expect(group(/Login/)).toBeTruthy()
  await userEvent.click(group(/Login/)!)
  expect(group(/Login/)).toBeNull()
  await userEvent.click(screen.getByRole("button", { name: /^Login/, expanded: false }))
  expect(group(/Login/)).toBeTruthy()
  await userEvent.click(screen.getByRole("button", { name: "Limpar" }))
  expect(group(/Login/)).toBeNull()
})

it("mostra a sandbox pedida, mesmo escondida pela busca", async () => {
  const onRevealed = vi.fn()
  function Page() {
    const [reveal, setReveal] = useState<string | null>(null)
    return (
      <>
        <button onClick={() => setReveal("sbx-2")}>mostrar</button>
        {ui({ onRevealed, reveal })}
      </>
    )
  }
  renderWithQuery(<Page />)
  await userEvent.type(field(), "token")
  await userEvent.click(screen.getByRole("button", { name: "mostrar" }))
  await waitFor(() => expect(group(/Cobrança/)).toHaveFocus())
  expect(onRevealed).toHaveBeenCalled()
  expect(field()).toHaveValue("")
})

it("não toma as teclas dos menus abertos na lista", async () => {
  renderWithQuery(ui())
  await userEvent.type(field(), "login")
  await userEvent.click(screen.getByRole("button", { name: "Ações de Login" }))
  await screen.findByRole("menu")
  await userEvent.keyboard("{Escape}")
  expect(field()).toHaveValue("login")
})

it("grupo recolhido numa busca abre de novo na seguinte", async () => {
  renderWithQuery(ui())
  await userEvent.type(field(), "token")
  await userEvent.click(group(/Login/)!)
  expect(group(/Login/)).toBeNull()
  await userEvent.type(field(), ".ts")
  expect(group(/Login/)).toBeTruthy()
})

it("Enter logo depois de digitar vale para o texto atual", async () => {
  const onSelect = vi.fn()
  renderWithQuery(ui({ onSelect }))
  deferred.held = NO_CRITERIA
  await userEvent.type(field(), "q{Enter}")
  expect(onSelect).toHaveBeenCalledWith(question)
})

it.each(["ArrowDown", "Enter", "Escape"])("%s durante a composição do texto fica com o teclado", async (key) => {
  const onSelect = vi.fn()
  renderWithQuery(ui({ onSelect }))
  await userEvent.type(field(), "log")
  fireEvent.keyDown(field(), { key, isComposing: true })
  expect(field()).toHaveFocus()
  expect(field()).toHaveValue("log")
  expect(onSelect).not.toHaveBeenCalled()
})

it("vazia, só convida a criar quem pode criar", () => {
  const view = renderWithQuery(ui({ sandboxes: [] }))
  expect(screen.getByText("Nenhuma sandbox ainda. Crie a primeira acima.")).toBeTruthy()
  view.unmount()
  renderWithQuery(ui({ sandboxes: [] }), { can: ["audit:read"] })
  expect(screen.getByText("Nenhuma sandbox para ver.")).toBeTruthy()
})

const endButton = (name: string) => screen.queryByRole("button", { name: `Encerrar ${name}` })

it("encerra pelo teclado, mostra que está encerrando e o erro mantém a linha", async () => {
  let fail: (err: Error) => void = () => {}
  api.killSession.mockReturnValueOnce(new Promise((_, reject) => (fail = reject)))
  const onEnded = vi.fn()
  const onSelect = vi.fn()
  renderWithQuery(ui({ onEnded, onSelect }))
  const row = screen.getByRole("button", { name: /^ativa\s?fix/ })
  // Irmãos: um botão dentro do outro não seria alcançado pelo teclado.
  expect(row).not.toContainElement(endButton("fix"))
  row.focus()
  await userEvent.tab()
  expect(endButton("fix")).toHaveFocus()
  await userEvent.keyboard("{Enter}")
  const dialog = await screen.findByRole("alertdialog", { name: "Encerrar fix?" })
  await userEvent.click(within(dialog).getByRole("button", { name: "Encerrar sessão" }))

  const busy = await screen.findByRole("button", { name: "Encerrando fix" })
  await waitFor(() => expect(busy).toHaveFocus())
  await userEvent.keyboard("{Enter}")
  expect(screen.queryByRole("alertdialog")).toBeNull()
  fireEvent.click(row)
  expect(onSelect).not.toHaveBeenCalled()
  expect(endButton("q")).toBeTruthy()

  fail(new Error("sem conexão"))
  await waitFor(() =>
    expect(toast.error).toHaveBeenCalledWith("Não foi possível encerrar fix", { description: "sem conexão" })
  )
  await waitFor(() => expect(endButton("fix")).toHaveFocus())
  expect(onEnded).not.toHaveBeenCalled()
})

it("encerrar a única sessão leva o foco à sandbox", async () => {
  api.killSession.mockResolvedValueOnce(undefined)
  const onEnded = vi.fn()
  renderWithQuery(ui({ sandboxes: [sandbox({ sessions: [fix] })], onEnded }))
  await userEvent.click(endButton("fix")!)
  await userEvent.click(within(await screen.findByRole("alertdialog")).getByRole("button", { name: "Encerrar sessão" }))
  await waitFor(() => expect(onEnded).toHaveBeenCalledWith(fix))
  await waitFor(() => expect(group(/Login/)).toHaveFocus())
})

it("quem já foi para o terminal enquanto a confirmação sumia fica nele", async () => {
  // O diálogo só termina de sumir quando a animação acaba.
  let fadeOut: () => void = () => {}
  const finished = new Promise<void>((done) => (fadeOut = done))
  Element.prototype.getAnimations = () => [{ finished } as unknown as Animation]
  try {
    api.killSession.mockResolvedValueOnce(undefined)
    const onEnded = vi.fn()
    renderWithQuery(
      <>
        {ui({ sandboxes: [sandbox({ sessions: [fix] })], onEnded })}
        <textarea aria-label="terminal" />
      </>
    )
    await userEvent.click(endButton("fix")!)
    await userEvent.click(
      within(await screen.findByRole("alertdialog")).getByRole("button", { name: "Encerrar sessão" })
    )
    await waitFor(() => expect(onEnded).toHaveBeenCalled())
    const terminal = screen.getByLabelText("terminal")
    terminal.focus()
    expect(document.querySelector("[role=alertdialog]")).not.toBeNull()
    fadeOut()
    await waitFor(() => expect(document.querySelector("[role=alertdialog]")).toBeNull())
    await new Promise((done) => setTimeout(done, 50))
    expect(terminal).toHaveFocus()
  } finally {
    delete (Element.prototype as Partial<Element>).getAnimations
  }
})

it("a confirmação de um resultado da busca fica aberta se ele sair da lista", async () => {
  api.killSession.mockResolvedValueOnce(undefined)
  const view = (session: typeof fix) => ui({ sandboxes: [sandbox({ sessions: [session] })] })
  function Page() {
    const [preview, setPreview] = useState(["Editing token.ts"])
    return (
      <>
        <button onClick={() => setPreview(["pronto"])}>nova saída</button>
        {view({ ...fix, preview })}
      </>
    )
  }
  renderWithQuery(<Page />)
  await userEvent.type(field(), "token")
  await userEvent.click(endButton("fix")!)
  const dialog = await screen.findByRole("alertdialog")
  fireEvent.click(screen.getByText("nova saída"))
  await waitFor(() => expect(endButton("fix")).toBeNull())
  await userEvent.click(within(dialog).getByRole("button", { name: "Encerrar sessão" }))
  expect(api.killSession).toHaveBeenLastCalledWith("sbx-1", "fix")
})

it.each([
  ["quem não pode abrir a sandbox", { can: ["sandbox:view"] }],
  ["uma sandbox sem conexão", { connected: false }],
])("não oferece encerrar para %s", (_, change) => {
  renderWithQuery(ui({ sandboxes: [sandbox({ sessions: [fix], ...change })] }))
  expect(screen.getByRole("button", { name: /^ativa\s?fix/ })).toBeTruthy()
  expect(endButton("fix")).toBeNull()
})

it("conta o que houve com a sandbox sem ambiente, e o que se perdeu com a recriada", () => {
  const lost = sandbox({ state: "failed", connected: false, loss: "container", lastError: "Removido por fora." })
  const back = sandbox({ id: "sbx-2", label: "Volta", lastError: "O ambiente foi recriado." })
  renderWithQuery(ui({ sandboxes: [lost, back] }))
  expect(screen.getByText("sem ambiente")).toBeTruthy()
  expect(screen.getAllByText("Removido por fora.")).toHaveLength(1)
  expect(screen.getByText("O ambiente foi recriado.")).toBeTruthy()
})

it("diz na suspensa por que o acesso dela foi cortado", async () => {
  const cut = { ...billing, ownerId: "ana", lastError: "Uma credencial antiga desta sandbox foi usada de novo." }
  renderWithQuery(ui({ sandboxes: [cut] }))
  if (!screen.queryByText(cut.lastError)) {
    await userEvent.click(screen.getByRole("button", { name: /Cobrança/, expanded: false }))
  }
  expect(await screen.findByText(cut.lastError)).toBeTruthy()
})

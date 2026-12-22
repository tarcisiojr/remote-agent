import { useState } from "react"
import { fireEvent, screen, waitFor } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { afterEach, expect, it, vi } from "vitest"

import { SidebarProvider } from "@/components/ui/sidebar"
import { OWNER_CAN, renderWithQuery } from "@/test/render"
import { makeSession } from "@/test/session"
import type { SandboxView } from "./model"
import { SandboxList } from "./sandbox-list"
import { NO_CRITERIA } from "./search"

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
  expect(screen.getByRole("button", { name: /fix/ })).toHaveFocus()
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
  expect(screen.queryByRole("button", { name: /fix/ })).toBeNull()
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

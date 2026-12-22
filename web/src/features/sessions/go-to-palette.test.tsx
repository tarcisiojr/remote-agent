import { useState } from "react"
import { act, fireEvent, screen, waitFor, within } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { afterEach, expect, it, vi } from "vitest"

import { makeSession } from "@/test/session"
import { GoToPalette, MAX_SHOWN } from "./go-to-palette"
import type { SandboxView } from "./model"
import { ANA, OWNER_CAN, renderWithQuery } from "@/test/render"

// Segura o valor adiado, como quando a lista ainda não alcançou a digitação.
const deferred = vi.hoisted(() => ({ held: undefined as unknown }))
vi.mock("react", async (importOriginal) => ({
  ...(await importOriginal<typeof import("react")>()),
  useDeferredValue: (value: unknown) => deferred.held ?? value,
}))
afterEach(() => {
  deferred.held = undefined
})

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
  ...p,
})

const at = new Date("2026-12-20T11:00:00Z")
const login = sandbox({
  repoUrl: "https://example.com/acme/api.git",
  sessions: [
    makeSession({}),
    makeSession({ key: "sbx-1/q", name: "q", label: "q", alert: { kind: "plan", text: "", at, waiting: true } }),
  ],
})
const billing = sandbox({ id: "sbx-2", title: "Cobrança", label: "Cobrança", state: "suspended", connected: false })
const empty = sandbox({ id: "sbx-3", title: "", label: "sbx-3" })

function setup(sandboxes = [login, billing, empty], can = ANA.can) {
  const onOpenSession = vi.fn()
  const onShowSandbox = vi.fn()
  let update: (next: SandboxView[]) => void = () => {}
  function Page() {
    const [open, setOpen] = useState(false)
    const [list, setList] = useState(sandboxes)
    update = setList
    return (
      <>
        <button onClick={() => setOpen(true)}>origem</button>
        <GoToPalette
          open={open}
          onOpenChange={setOpen}
          sandboxes={list}
          onOpenSession={onOpenSession}
          onShowSandbox={onShowSandbox}
        />
      </>
    )
  }
  renderWithQuery(<Page />, { can })
  return { onOpenSession, onShowSandbox, update: (next: SandboxView[]) => act(() => update(next)) }
}

async function openPalette() {
  await userEvent.click(screen.getByRole("button", { name: "origem" }))
  const input = await screen.findByRole("combobox", { name: "Ir para sessão ou sandbox" })
  await waitFor(() => expect(input).toHaveFocus())
  return input
}

/** Nome da sessão na linha, sem o texto do ícone. */
const sessionName = (option: HTMLElement) => option.querySelector(".font-mono")?.textContent
const selected = () => screen.getByRole("option", { selected: true })

it("abre pelo teclado a sessão achada pelo repositório", async () => {
  const { onOpenSession } = setup()
  const input = await openPalette()
  await userEvent.keyboard("ACME/api")
  expect(screen.getByRole("status")).toHaveTextContent("2 resultados")
  expect(screen.getAllByRole("option")[0]).toHaveTextContent("repositório: example.com/acme/api")
  expect(screen.getAllByText("acme/api", { selector: "mark" })).toHaveLength(2)

  expect(selected()).toHaveTextContent("plano para aprovar")
  await userEvent.keyboard("{ArrowDown}")
  expect(selected()).toHaveTextContent("ativa")
  expect(input).toHaveAttribute("aria-activedescendant", selected().id)
  await userEvent.keyboard("{Enter}")
  expect(onOpenSession).toHaveBeenCalledWith(login.sessions[0])
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull())
  expect(screen.getByRole("button", { name: "origem" })).not.toHaveFocus()
})

it("mostra a suspensa sem retomar", async () => {
  const { onOpenSession, onShowSandbox } = setup()
  await openPalette()
  await userEvent.keyboard("cobranca")
  expect(selected()).toHaveTextContent("suspensa")
  await userEvent.click(selected())
  expect(onShowSandbox).toHaveBeenCalledWith(billing)
  expect(onOpenSession).not.toHaveBeenCalled()
})

it("devolve o foco com Esc e recomeça vazia", async () => {
  setup()
  await openPalette()
  await userEvent.keyboard("login{Escape}")
  await waitFor(() => expect(screen.getByRole("button", { name: "origem" })).toHaveFocus())
  expect(await openPalette()).toHaveValue("")
})

it("dá a volta com as setas e segue o mouse", async () => {
  setup()
  await openPalette()
  const options = screen.getAllByRole("option")
  expect(options).toHaveLength(4)
  await userEvent.keyboard("{ArrowUp}")
  expect(options[3]).toHaveAttribute("aria-selected", "true")
  expect(options[3]).toHaveTextContent("sem sessão")
  await userEvent.keyboard("{ArrowDown}")
  expect(options[0]).toHaveAttribute("aria-selected", "true")
  await userEvent.hover(options[2])
  expect(options[2]).toHaveAttribute("aria-selected", "true")
})

it("diz que não achou e oferece limpar", async () => {
  const { onOpenSession, onShowSandbox } = setup()
  const input = await openPalette()
  await userEvent.keyboard("inexistente{Enter}{ArrowDown}")
  expect(screen.getByRole("status")).toHaveTextContent("0 resultados")
  expect(screen.getByText("Nenhuma sessão ou sandbox com essas palavras.")).toBeTruthy()
  expect(onOpenSession).not.toHaveBeenCalled()
  expect(onShowSandbox).not.toHaveBeenCalled()
  await userEvent.click(screen.getByRole("button", { name: "Limpar busca" }))
  expect(input).toHaveValue("")
  expect(input).toHaveFocus()
  expect(screen.getAllByRole("option")).toHaveLength(4)
})

it("orienta quem ainda não tem sandbox", async () => {
  setup([])
  await openPalette()
  expect(screen.getByText(/Crie a primeira na barra lateral/)).toBeTruthy()
  expect(screen.queryByRole("button", { name: "Limpar busca" })).toBeNull()
})

it("limita as linhas, mas conta todos os resultados", async () => {
  setup(Array.from({ length: 200 }, (_, i) => sandbox({ id: `sbx-${i}` })))
  await openPalette()
  expect(within(screen.getByRole("listbox")).getAllByRole("option")).toHaveLength(MAX_SHOWN)
  expect(screen.getByRole("status")).toHaveTextContent("200 resultados, mostrando os 50 primeiros")
})

/** A sessão "fix" passa a esperar a pessoa há mais tempo e sobe na lista. */
const reordered = [
  {
    ...login,
    sessions: [{ ...login.sessions[0], alert: { ...login.sessions[1].alert!, at: new Date(0) } }, login.sessions[1]],
  },
  billing,
  empty,
]

it.each(["", "acme"])("com o texto '%s', a lista se reordena sem trocar a escolha", async (text) => {
  const { onOpenSession, update } = setup()
  await openPalette()
  if (text) {
    await userEvent.keyboard(text)
  }
  const chosen = selected().id
  expect(sessionName(selected())).toBe("q")
  update(reordered)
  expect(sessionName(screen.getAllByRole("option")[0])).toBe("fix")
  expect(sessionName(selected())).toBe("q")
  expect(selected().id).not.toBe(chosen)
  await userEvent.keyboard("{Enter}")
  expect(onOpenSession).toHaveBeenCalledWith(login.sessions[1])
})

it("se o escolhido some da lista, Enter não abre outro no lugar", async () => {
  const { onOpenSession, onShowSandbox, update } = setup()
  const input = await openPalette()
  update([{ ...login, sessions: [login.sessions[0]] }, billing, empty])
  expect(screen.queryByRole("option", { selected: true })).toBeNull()
  expect(input).not.toHaveAttribute("aria-activedescendant")
  await userEvent.keyboard("{Enter}")
  expect(onOpenSession).not.toHaveBeenCalled()
  expect(onShowSandbox).not.toHaveBeenCalled()
  await userEvent.keyboard("{ArrowUp}")
  expect(screen.getAllByRole("option").at(-1)).toHaveAttribute("aria-selected", "true")
  update([login, billing, empty])
  await userEvent.keyboard("{ArrowDown}{Enter}")
  expect(onOpenSession).toHaveBeenCalledWith(login.sessions[1])
})

it("Enter logo depois de digitar vale para o texto atual", async () => {
  const { onOpenSession, onShowSandbox } = setup()
  const input = await openPalette()
  deferred.held = ""
  fireEvent.change(input, { target: { value: "cobranca" } })
  expect(sessionName(selected())).toBe("q")
  await userEvent.keyboard("{Enter}")
  expect(onShowSandbox).toHaveBeenCalledWith(billing)
  expect(onOpenSession).not.toHaveBeenCalled()
})

it("Enter e setas durante a composição do texto não escolhem", async () => {
  const { onOpenSession } = setup()
  const input = await openPalette()
  const before = selected().id
  fireEvent.keyDown(input, { key: "ArrowDown", isComposing: true })
  fireEvent.keyDown(input, { key: "Enter", isComposing: true })
  expect(selected().id).toBe(before)
  expect(onOpenSession).not.toHaveBeenCalled()
})

it("não manda criar sandbox a quem não cria", async () => {
  setup([], ["audit:read"])
  await openPalette()
  expect(screen.getByText("Nenhuma sandbox para ver.")).toBeTruthy()
})

import { useState } from "react"
import { render, screen, waitFor, within } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { expect, it, vi } from "vitest"

import { makeSession } from "@/test/session"
import { GoToPalette, MAX_SHOWN } from "./go-to-palette"
import type { SandboxView } from "./model"

const sandbox = (p: Partial<SandboxView>): SandboxView => ({
  id: "sbx-1",
  title: "Login",
  label: "Login",
  state: "running",
  connected: true,
  saveWip: false,
  ports: [],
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

function setup(sandboxes = [login, billing, empty]) {
  const onOpenSession = vi.fn()
  const onShowSandbox = vi.fn()
  function Page() {
    const [open, setOpen] = useState(false)
    return (
      <>
        <button onClick={() => setOpen(true)}>origem</button>
        <GoToPalette
          open={open}
          onOpenChange={setOpen}
          sandboxes={sandboxes}
          onOpenSession={onOpenSession}
          onShowSandbox={onShowSandbox}
        />
      </>
    )
  }
  render(<Page />)
  return { onOpenSession, onShowSandbox }
}

async function openPalette() {
  await userEvent.click(screen.getByRole("button", { name: "origem" }))
  const input = await screen.findByRole("combobox", { name: "Ir para sessão ou sandbox" })
  await waitFor(() => expect(input).toHaveFocus())
  return input
}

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

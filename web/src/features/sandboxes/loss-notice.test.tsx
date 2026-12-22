import { createRef } from "react"
import { screen, waitFor, within } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { beforeEach, expect, it, vi } from "vitest"

import { OWNER_CAN, renderWithQuery } from "@/test/render"
import { ApiError } from "@/lib/api/types"
import type { SandboxView } from "../sessions/model"
import { LossNotice } from "./loss-notice"

const { api, toast } = vi.hoisted(() => ({
  api: { resumeSandbox: vi.fn(), deleteSandbox: vi.fn(), suspendSandbox: vi.fn() },
  toast: { success: vi.fn(), error: vi.fn() },
}))
vi.mock("@/lib/api", () => ({ api }))
vi.mock("sonner", () => ({ toast }))

const lost = (p: Partial<SandboxView> = {}): SandboxView => ({
  id: "sbx-abc",
  title: "Login",
  label: "Login",
  state: "failed",
  connected: false,
  saveWip: true,
  sessions: [],
  ports: [],
  can: OWNER_CAN.sandbox,
  loss: "container",
  lastError: "O ambiente foi removido por fora.",
  ...p,
})

beforeEach(() => {
  vi.clearAllMocks()
  for (const fn of Object.values(api)) fn.mockResolvedValue(undefined)
})

it.each([
  ["container", /conversas voltam como estavam/],
  ["home", /as conversas se perderam/],
] as const)("com a perda %s, conta o que não volta antes de retomar", async (loss, text) => {
  renderWithQuery(<LossNotice sandbox={lost({ loss })} />)
  expect(screen.getByText("O ambiente foi removido por fora.")).toBeTruthy()
  await userEvent.click(screen.getByRole("button", { name: "Retomar Login" }))
  const dialog = await screen.findByRole("alertdialog")
  expect(within(dialog).getByText(text)).toBeTruthy()
  expect(within(dialog).getByText(/fora do workspace.*se perdeu/)).toBeTruthy()
  expect(api.resumeSandbox).not.toHaveBeenCalled()
  await userEvent.click(within(dialog).getByRole("button", { name: "Recriar e retomar" }))
  await waitFor(() => expect(api.resumeSandbox).toHaveBeenCalledWith("sbx-abc"))
  await waitFor(() => expect(screen.queryByRole("alertdialog")).toBeNull())
})

it.each([
  ["container", /conversas podem não voltar/],
  ["home", /as conversas se perderam/],
] as const)("na dúvida sobre o volume, com a perda %s, não promete que o código volta", async (loss, text) => {
  const lastError =
    "O ambiente desta sandbox foi removido por fora da plataforma. A recriação começou e não terminou: não dá para saber se o volume é o original; quem administra a plataforma precisa conferir o que há nele antes, porque a próxima tentativa pode usá-lo como está, mesmo vazio: ra-ws-sbx-abc"
  renderWithQuery(<LossNotice sandbox={lost({ loss, lastError })} />)
  await userEvent.click(screen.getByRole("button", { name: "Retomar Login" }))
  const dialog = await screen.findByRole("alertdialog")
  expect(within(dialog).getByText(/mesmo vazio/)).toBeTruthy()
  expect(within(dialog).getByText(text)).toBeTruthy()
  expect(within(dialog).queryByText(/como estava/)).toBeNull()
})

it("cancelar não muda nada", async () => {
  renderWithQuery(<LossNotice sandbox={lost()} />)
  await userEvent.click(screen.getByRole("button", { name: "Retomar Login" }))
  await userEvent.click(await screen.findByRole("button", { name: "Cancelar" }))
  await waitFor(() => expect(screen.queryByRole("alertdialog")).toBeNull())
  expect(api.resumeSandbox).not.toHaveBeenCalled()
})

it("sem o código, só oferece apagar", async () => {
  renderWithQuery(<LossNotice sandbox={lost({ loss: "workspace" })} />)
  expect(screen.queryByRole("button", { name: /Retomar/ })).toBeNull()
  await userEvent.click(screen.getByRole("button", { name: "Apagar Login" }))
  const dialog = await screen.findByRole("alertdialog")
  expect(within(dialog).getByText(/não acha o código dela/)).toBeTruthy()
  await userEvent.click(within(dialog).getByRole("button", { name: "Apagar sandbox" }))
  await waitFor(() => expect(api.deleteSandbox).toHaveBeenCalledWith("sbx-abc"))
})

it("quem só vê a sandbox lê o motivo, sem os botões", () => {
  renderWithQuery(<LossNotice sandbox={lost({ can: ["sandbox:view"] })} />)
  expect(screen.getByText("O ambiente foi removido por fora.")).toBeTruthy()
  expect(screen.queryByRole("button")).toBeNull()
})

it("no limite de ligadas, suspende uma e recupera", async () => {
  api.resumeSandbox.mockRejectedValueOnce(
    new ApiError(409, "running_limit", "limite", [{ id: "sbx-2", title: "Outra" }])
  )
  renderWithQuery(<LossNotice sandbox={lost()} />)
  await userEvent.click(screen.getByRole("button", { name: "Retomar Login" }))
  await userEvent.click(await screen.findByRole("button", { name: "Recriar e retomar" }))
  await userEvent.click(await screen.findByRole("button", { name: "Suspender Outra e continuar" }))
  await waitFor(() => expect(api.resumeSandbox).toHaveBeenCalledTimes(2))
  expect(toast.error).not.toHaveBeenCalled()
})

it("o foco volta ao botão ao cancelar e vai ao cabeçalho ao confirmar", async () => {
  const header = createRef<HTMLButtonElement>()
  renderWithQuery(
    <>
      <button ref={header}>cabeçalho</button>
      <LossNotice sandbox={lost()} header={header} />
    </>
  )
  const resume = screen.getByRole("button", { name: "Retomar Login" })
  await userEvent.click(resume)
  await userEvent.click(await screen.findByRole("button", { name: "Cancelar" }))
  await waitFor(() => expect(document.activeElement).toBe(resume))
  await userEvent.click(resume)
  await userEvent.click(await screen.findByRole("button", { name: "Recriar e retomar" }))
  await waitFor(() => expect(document.activeElement).toBe(header.current))
})

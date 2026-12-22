import { screen, waitFor } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { beforeEach, expect, it, vi } from "vitest"

import { TEAM_WEB, renderWithQuery } from "@/test/render"
import type { Me } from "@/lib/api"
import { NewSandboxPopover } from "./new-sandbox-popover"

const { api, toast } = vi.hoisted(() => ({
  api: { listBlueprints: vi.fn(), createSandbox: vi.fn() },
  toast: { success: vi.fn(), error: vi.fn() },
}))
vi.mock("@/lib/api", () => ({ api }))
vi.mock("sonner", () => ({ toast }))

beforeEach(() => {
  vi.clearAllMocks()
  api.listBlueprints.mockResolvedValue([])
})

async function open(me: Partial<Me> = {}) {
  const user = userEvent.setup()
  const onCreated = vi.fn()
  renderWithQuery(<NewSandboxPopover onCreated={onCreated} />, me)
  await user.click(screen.getByRole("button", { name: "Nova sandbox" }))
  await screen.findByLabelText("Repositório")
  return { user, onCreated }
}

it("cria a sandbox só com o que foi preenchido", async () => {
  api.createSandbox.mockResolvedValue({ id: "sbx-1" })
  const { user, onCreated } = await open()
  await user.type(screen.getByLabelText("Do que se trata"), " Corrigir o login ")
  await user.type(screen.getByLabelText("Repositório"), "https://gitlab.com/g/p")
  await user.click(screen.getByRole("button", { name: "Criar sandbox" }))
  await waitFor(() => expect(onCreated).toHaveBeenCalledWith("sbx-1"))
  expect(api.createSandbox).toHaveBeenCalledWith({
    title: "Corrigir o login",
    blueprint: "auto",
    repoUrl: "https://gitlab.com/g/p",
    branch: undefined,
    saveWip: undefined,
  })
})

it("não envia um repositório inválido", async () => {
  const { user } = await open()
  await user.type(screen.getByLabelText("Repositório"), "http://gitlab.com/g/p")
  await user.tab()
  expect(await screen.findByText(/Use a URL HTTPS/)).toBeInTheDocument()
  expect(screen.getByRole("button", { name: "Criar sandbox" })).toBeDisabled()
})

it("mostra por que não criou e mantém o formulário", async () => {
  api.createSandbox.mockRejectedValue(new Error("limite de 5 sandboxes"))
  const { user, onCreated } = await open()
  await user.click(screen.getByRole("button", { name: "Criar sandbox" }))
  await waitFor(() =>
    expect(toast.error).toHaveBeenCalledWith("Não foi possível criar a sandbox", {
      description: "limite de 5 sandboxes",
    })
  )
  expect(onCreated).not.toHaveBeenCalled()
  expect(screen.getByLabelText("Repositório")).toBeInTheDocument()
})

it("põe a sandbox num time de quem tem um", async () => {
  api.createSandbox.mockResolvedValue({ id: "sbx-1" })
  const { user } = await open({ teams: [TEAM_WEB] })
  await user.click(screen.getByRole("combobox", { name: "Quem vê" }))
  await user.click(await screen.findByRole("option", { name: "Time Web" }))
  expect(await screen.findByText(/O terminal continua só seu/)).toBeInTheDocument()
  await user.click(screen.getByRole("button", { name: "Criar sandbox" }))
  await waitFor(() => expect(api.createSandbox).toHaveBeenCalledWith(expect.objectContaining({ teamId: "team-web" })))
})

it("não fala de times a quem não está em nenhum", async () => {
  await open()
  expect(screen.queryByLabelText("Quem vê")).toBeNull()
})

import { screen, waitFor } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { beforeEach, expect, it, vi } from "vitest"

import { account, PERSONAL_ACCOUNT, policy, TEAM_WEB, renderWithQuery } from "@/test/render"
import type { Me } from "@/lib/api"
import { NewSandboxPopover } from "./new-sandbox-popover"

const { api, toast } = vi.hoisted(() => ({
  api: {
    listBlueprints: vi.fn(),
    createSandbox: vi.fn(),
    suspendSandbox: vi.fn(),
    getPolicy: vi.fn(),
    matchConnection: vi.fn(),
  },
  toast: { success: vi.fn(), error: vi.fn() },
}))
vi.mock("@/lib/api", () => ({ api }))
vi.mock("sonner", () => ({ toast }))

beforeEach(() => {
  vi.clearAllMocks()
  api.listBlueprints.mockResolvedValue([])
  api.getPolicy.mockResolvedValue(policy({ sizes: [] }))
  api.matchConnection.mockResolvedValue({ connectionId: "", reason: "not_connected", candidates: [] })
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

it("avisa que sem conta só clona repositório público, e deixa criar", async () => {
  const { user } = await open()
  await user.type(screen.getByLabelText("Repositório"), "https://gitlab.com/g/p")
  expect(await screen.findByText(/só dá para clonar repositório público/)).toBeInTheDocument()
  expect(screen.queryByLabelText("Conta de código")).toBeNull()
  expect(screen.getByRole("button", { name: "Criar sandbox" })).toBeEnabled()
})

it("mostra a conta do repositório quando há mais de uma e deixa trocar", async () => {
  api.matchConnection.mockResolvedValue({
    connectionId: "con-trabalho",
    reason: "",
    candidates: [account(), PERSONAL_ACCOUNT],
  })
  api.createSandbox.mockResolvedValue({ id: "sbx-1" })
  const { user, onCreated } = await open()
  await user.type(screen.getByLabelText("Repositório"), "https://gitlab.com/g/p")
  const field = await screen.findByLabelText("Conta de código")
  expect(field).toHaveTextContent("Trabalho")
  await user.click(field)
  await user.click(await screen.findByRole("option", { name: "Pessoal" }))
  await user.click(screen.getByRole("button", { name: "Criar sandbox" }))
  await waitFor(() => expect(onCreated).toHaveBeenCalled())
  expect(api.createSandbox).toHaveBeenCalledWith(expect.objectContaining({ connectionId: "con-pessoal" }))
})

it("não envia a conta escolhida para o servidor anterior", async () => {
  api.matchConnection.mockImplementation(async (url: string) =>
    url.startsWith("https://gitlab.com")
      ? { connectionId: "con-trabalho", reason: "", candidates: [account(), PERSONAL_ACCOUNT] }
      : { connectionId: "", reason: "not_connected", candidates: [] }
  )
  api.createSandbox.mockResolvedValue({ id: "sbx-1" })
  const { user, onCreated } = await open()
  const repo = screen.getByLabelText("Repositório")
  await user.type(repo, "https://gitlab.com/g/p")
  await user.click(await screen.findByLabelText("Conta de código"))
  await user.click(await screen.findByRole("option", { name: "Pessoal" }))
  await user.clear(repo)
  await user.type(repo, "https://github.com/g/p{Enter}")
  await waitFor(() => expect(onCreated).toHaveBeenCalled())
  expect(api.createSandbox).toHaveBeenCalledWith(expect.objectContaining({ connectionId: undefined }))
})

it("escolhe entre os tamanhos do time, e esquece o que ele não permite", async () => {
  api.createSandbox.mockResolvedValue({ id: "sbx-1" })
  api.getPolicy.mockImplementation((teamId: string) =>
    Promise.resolve(teamId ? policy({ sizes: [{ name: "Pequeno", cpus: 1, memoryMb: 2048 }] }) : policy())
  )
  const { user, onCreated } = await open({ teams: [TEAM_WEB] })
  await user.click(await screen.findByRole("combobox", { name: "Tamanho" }))
  await user.click(await screen.findByRole("option", { name: "Médio · 2 CPUs · 4 GB" }))
  await user.click(screen.getByRole("combobox", { name: "Quem vê" }))
  await user.click(await screen.findByRole("option", { name: "Time Web" }))
  await waitFor(() => expect(screen.getByRole("combobox", { name: "Tamanho" })).toHaveTextContent("O do blueprint"))
  await user.click(screen.getByRole("combobox", { name: "Tamanho" }))
  await user.click(await screen.findByRole("option", { name: "Pequeno · 1 CPU · 2 GB" }))
  await user.click(screen.getByRole("button", { name: "Criar sandbox" }))
  await waitFor(() => expect(onCreated).toHaveBeenCalled())
  expect(api.createSandbox).toHaveBeenCalledWith(expect.objectContaining({ size: "Pequeno", teamId: "team-web" }))
})

it("no limite de ligadas, suspende uma e cria sem perder o formulário", async () => {
  api.createSandbox
    .mockRejectedValueOnce(
      Object.assign(new Error("limite"), { code: "running_limit", sandboxes: [{ id: "sbx-9", title: "Fila" }] })
    )
    .mockResolvedValueOnce({ id: "sbx-1" })
  api.suspendSandbox.mockResolvedValue({ id: "sbx-9" })
  const { user, onCreated } = await open()
  await user.type(screen.getByLabelText("Do que se trata"), "Corrigir o login")
  await user.click(screen.getByRole("button", { name: "Criar sandbox" }))
  await user.click(await screen.findByRole("button", { name: "Suspender Fila e continuar" }))
  await waitFor(() => expect(onCreated).toHaveBeenCalledWith("sbx-1"))
  expect(api.suspendSandbox).toHaveBeenCalledWith("sbx-9")
  expect(api.createSandbox).toHaveBeenLastCalledWith(expect.objectContaining({ title: "Corrigir o login" }))
  expect(toast.error).not.toHaveBeenCalled()
})

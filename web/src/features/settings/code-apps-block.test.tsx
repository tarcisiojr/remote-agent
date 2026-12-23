import { screen, waitFor, within } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { beforeEach, expect, it, vi } from "vitest"

import type { CodeApp } from "@/lib/api"
import { renderWithQuery } from "@/test/render"
import { CodeAppsBlock } from "./code-apps-block"

const { api, toast } = vi.hoisted(() => ({
  api: {
    listCodeApps: vi.fn(),
    createCodeApp: vi.fn(),
    updateCodeApp: vi.fn(),
    deleteCodeApp: vi.fn(),
    getConnectionOptions: vi.fn(),
  },
  toast: { success: vi.fn(), error: vi.fn() },
}))
vi.mock("@/lib/api", () => ({ api }))
vi.mock("sonner", () => ({ toast }))

const callbackUrl = "https://agentes.example.com/api/auth/connection"
const HUB: CodeApp = {
  id: "app-gh",
  provider: "github",
  baseUrl: "https://github.com",
  clientId: "Iv1.abc",
  slug: "acme-agentes",
  accounts: 2,
}

beforeEach(() => {
  vi.resetAllMocks()
  api.listCodeApps.mockResolvedValue({ items: [HUB], callbackUrl })
  api.getConnectionOptions.mockResolvedValue({
    items: [
      { provider: "gitlab", name: "GitLab", baseUrl: "https://git.acme.example.com" },
      { provider: "github", name: "GitHub", baseUrl: "https://github.com" },
    ],
    apps: [],
    tokensOff: false,
  })
  api.createCodeApp.mockResolvedValue({ ...HUB, provider: "gitlab", baseUrl: "https://git.example.com" })
  api.updateCodeApp.mockResolvedValue(HUB)
  api.deleteCodeApp.mockResolvedValue(undefined)
})

it("cadastra a aplicação com o endereço de retorno à mão", async () => {
  api.listCodeApps.mockResolvedValue({ items: [], callbackUrl })
  renderWithQuery(<CodeAppsBlock />)
  await userEvent.click(await screen.findByRole("button", { name: "Cadastrar aplicação" }))
  const form = within(screen.getByRole("form", { name: "Cadastrar aplicação" }))
  expect(form.getByText(callbackUrl)).toBeInTheDocument()
  expect(form.queryByLabelText(/Nome do App/)).toBeNull()
  expect(form.getByRole("button", { name: "Salvar" })).toBeDisabled()
  await userEvent.type(form.getByLabelText("Endereço"), "https://git.example.com")
  await userEvent.type(form.getByLabelText("Application ID"), " id-1 ")
  await userEvent.type(form.getByLabelText("Secret"), "s3gredo{Enter}")
  await waitFor(() => expect(toast.success).toHaveBeenCalledWith("Aplicação do GitLab em git.example.com salva"))
  expect(api.createCodeApp).toHaveBeenCalledWith({
    provider: "gitlab",
    baseUrl: "https://git.example.com",
    clientId: "id-1",
    clientSecret: "s3gredo",
    slug: undefined,
  })
  expect(screen.queryByRole("form")).toBeNull()
})

it("diz o que o GitHub App precisa", async () => {
  renderWithQuery(<CodeAppsBlock />)
  await userEvent.click(await screen.findByRole("button", { name: "Cadastrar aplicação" }))
  await userEvent.click(screen.getByLabelText("Servidor"))
  await userEvent.click(await screen.findByRole("option", { name: "GitHub (GitHub App)" }))
  for (const name of ["Contents", "Pull requests", "Issues", "Workflows", "Projects"]) {
    expect(screen.getByText(name)).toBeInTheDocument()
  }
  expect(screen.getByLabelText(/Nome do App/)).toBeInTheDocument()
})

it("troca só o que mudou, sem reenviar o segredo", async () => {
  renderWithQuery(<CodeAppsBlock />)
  await userEvent.click(await screen.findByRole("button", { name: "Editar a aplicação do GitHub em github.com" }))
  expect(screen.queryByLabelText("Endereço")).toBeNull()
  expect(screen.getByRole("button", { name: "Salvar" })).toBeDisabled()
  const slug = screen.getByLabelText(/Nome do App/)
  await userEvent.clear(slug)
  await userEvent.type(slug, "acme-novo{Enter}")
  await waitFor(() => expect(api.updateCodeApp).toHaveBeenCalledWith("app-gh", { slug: "acme-novo" }))
})

it("antes de apagar, diz quantas contas param", async () => {
  renderWithQuery(<CodeAppsBlock />)
  await userEvent.click(await screen.findByRole("button", { name: "Apagar a aplicação do GitHub em github.com" }))
  expect(screen.getByText(/2 contas conectadas por ela\. Elas param/)).toBeInTheDocument()
  await userEvent.click(screen.getByRole("button", { name: "Apagar aplicação" }))
  await waitFor(() => expect(api.deleteCodeApp).toHaveBeenCalledWith("app-gh"))
})

it("diz quando não conseguiu ler nem salvar", async () => {
  api.listCodeApps.mockRejectedValueOnce(new Error("fora do ar"))
  api.updateCodeApp.mockRejectedValue(new Error("cofre fora do ar"))
  renderWithQuery(<CodeAppsBlock />)
  await userEvent.click(await screen.findByRole("button", { name: "Tentar de novo" }))
  await userEvent.click(await screen.findByRole("button", { name: /^Editar a aplicação/ }))
  await userEvent.type(screen.getByLabelText("Client secret"), "novo{Enter}")
  await waitFor(() => expect(toast.error).toHaveBeenCalled())
  await userEvent.click(screen.getByRole("button", { name: "Cancelar" }))
  expect(screen.queryByRole("form")).toBeNull()
})

it("sem endereço digitado, usa e mostra o servidor desta instalação", async () => {
  renderWithQuery(<CodeAppsBlock />)
  await userEvent.click(await screen.findByRole("button", { name: "Cadastrar aplicação" }))
  expect(await screen.findByPlaceholderText("https://git.acme.example.com")).toBe(screen.getByLabelText("Endereço"))
  await userEvent.type(screen.getByLabelText("Application ID"), "id-1")
  await userEvent.type(screen.getByLabelText("Secret"), "s3gredo{Enter}")
  await waitFor(() =>
    expect(api.createCodeApp).toHaveBeenCalledWith(expect.objectContaining({ baseUrl: "https://git.acme.example.com" }))
  )
})

it("sem saber o servidor da instalação, só salva com o endereço digitado", async () => {
  api.getConnectionOptions.mockRejectedValue(new Error("fora do ar"))
  renderWithQuery(<CodeAppsBlock />)
  await userEvent.click(await screen.findByRole("button", { name: "Cadastrar aplicação" }))
  await userEvent.type(screen.getByLabelText("Application ID"), "id-1")
  await userEvent.type(screen.getByLabelText("Secret"), "s3gredo")
  expect(screen.getByRole("button", { name: "Salvar" })).toBeDisabled()
  await userEvent.type(screen.getByLabelText("Endereço"), "https://git.example.com")
  expect(screen.getByRole("button", { name: "Salvar" })).toBeEnabled()
})

it("com a chave privada, os times usam o App, e o nome dele vem do GitHub", async () => {
  renderWithQuery(<CodeAppsBlock />)
  await userEvent.click(await screen.findByRole("button", { name: /^Editar a aplicação/ }))
  await userEvent.type(screen.getByLabelText("Chave privada (opcional)"), "PEM")
  expect(screen.queryByLabelText(/Nome do App/)).toBeNull()
  await userEvent.click(screen.getByRole("button", { name: "Salvar" }))
  await waitFor(() => expect(api.updateCodeApp).toHaveBeenCalledWith("app-gh", { privateKey: "PEM" }))
})

it("com a chave guardada, não a mostra nem pede o nome", async () => {
  api.listCodeApps.mockResolvedValue({ items: [{ ...HUB, hasKey: true }], callbackUrl })
  renderWithQuery(<CodeAppsBlock />)
  expect(await screen.findByText(/times podem usar o App instalado/)).toBeInTheDocument()
  await userEvent.click(screen.getByRole("button", { name: /^Editar a aplicação/ }))
  expect(screen.getByLabelText("Chave privada")).toHaveValue("")
  expect(screen.queryByLabelText(/Nome do App/)).toBeNull()
})

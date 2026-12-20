import { screen, waitFor, within } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { beforeEach, expect, it, vi } from "vitest"

import { renderWithQuery } from "@/test/render"
import { ScmSection } from "./scm-section"

const { api, toast } = vi.hoisted(() => ({
  api: {
    getGitHub: vi.fn(),
    connectGitHub: vi.fn(),
    disconnectGitHub: vi.fn(),
    getGitLab: vi.fn(),
    getScmPermissions: vi.fn(),
  },
  toast: { success: vi.fn(), error: vi.fn() },
}))
vi.mock("@/lib/api", () => ({ api }))
vi.mock("sonner", () => ({ toast }))

const connected = { configured: true, baseUrl: "https://github.com", username: "ana" }
const fineGrained = {
  kind: "fine-grained",
  permissions: [
    { key: "contents", state: "granted", detail: "Leitura e escrita em dono/api." },
    { key: "issues", state: "missing", detail: "Falta leitura e escrita em dono/api." },
    { key: "boards", state: "unknown", detail: "Use um token clássico com o escopo project." },
  ],
}

beforeEach(() => {
  vi.clearAllMocks()
  api.getGitHub.mockResolvedValue(connected)
  api.getScmPermissions.mockResolvedValue(fineGrained)
  api.connectGitHub.mockResolvedValue(connected)
  api.disconnectGitHub.mockResolvedValue(undefined)
})

it("mostra o que o token permite e o que falta", async () => {
  renderWithQuery(<ScmSection provider="github" />)
  const list = await screen.findByRole("list")
  expect(api.getScmPermissions).toHaveBeenCalledWith("github")
  expect(screen.getByText(/Token fine-grained, 1 permissão falta/)).toBeTruthy()
  const issues = within(list)
    .getByText(/Comentar, fechar e pôr labels/)
    .closest("li")!
  expect(within(issues).getByText(": Falta")).toBeTruthy()
  expect(within(issues).getByText("Falta leitura e escrita em dono/api.")).toBeTruthy()
  const boards = within(list)
    .getByText(/GitHub Projects/)
    .closest("li")!
  expect(within(boards).getByText(": Não conferido")).toBeTruthy()
  expect(
    within(list)
      .getByText(/Clonar e enviar/)
      .closest("li")!.textContent
  ).toContain("Permitido")
})

it("confere de novo sob pedido", async () => {
  renderWithQuery(<ScmSection provider="github" />)
  await screen.findByRole("list")
  api.getScmPermissions.mockResolvedValue({ kind: "clássico", permissions: [] })
  await userEvent.click(screen.getByRole("button", { name: "Conferir de novo" }))
  await waitFor(() => expect(screen.getByText("Token clássico")).toBeTruthy())
  expect(api.getScmPermissions).toHaveBeenCalledTimes(2)
})

it("conta as permissões que faltam no plural e nomeia as do GitLab", async () => {
  api.getGitLab.mockResolvedValue({ ...connected, baseUrl: "https://gitlab.com" })
  api.getScmPermissions.mockResolvedValue({
    kind: "pessoal",
    permissions: [
      { key: "merge_requests", state: "missing", detail: "Inclua o escopo api." },
      { key: "boards", state: "missing", detail: "Inclua o escopo api." },
      { key: "novidade", state: "granted", detail: "Chave que a interface não conhece." },
    ],
  })
  renderWithQuery(<ScmSection provider="gitlab" />)
  expect(await screen.findByText(/2 permissões faltam/)).toBeTruthy()
  expect(screen.getByText("Abrir merge requests")).toBeTruthy()
  expect(screen.getByText("Mover cartões nos quadros")).toBeTruthy()
  expect(screen.getByText("novidade")).toBeTruthy()
})

it("avisa quando não consegue conferir", async () => {
  api.getScmPermissions.mockRejectedValue(new Error("O GitHub não respondeu"))
  renderWithQuery(<ScmSection provider="github" />)
  expect(await screen.findByText(/as permissões/)).toBeTruthy()
})

it("não confere permissões sem conta conectada", async () => {
  api.getGitHub.mockResolvedValue({ configured: false, baseUrl: "https://github.com", username: "" })
  renderWithQuery(<ScmSection provider="github" />)
  expect(await screen.findByLabelText("Token de acesso pessoal")).toBeTruthy()
  expect(api.getScmPermissions).not.toHaveBeenCalled()
})

it("conecta com o token e desconecta", async () => {
  api.getGitHub.mockResolvedValue({ configured: false, baseUrl: "https://github.com", username: "" })
  renderWithQuery(<ScmSection provider="github" />)
  const token = await screen.findByLabelText("Token de acesso pessoal")
  const submit = screen.getByRole("button", { name: "Conectar" }) as HTMLButtonElement
  expect(submit.disabled).toBe(true)
  await userEvent.type(screen.getByLabelText("Endereço do GitHub"), "https://git.empresa.com")
  await userEvent.type(token, "github_pat_x{Enter}")
  await waitFor(() => expect(api.connectGitHub).toHaveBeenCalledWith("https://git.empresa.com", "github_pat_x"))
  expect(toast.success).toHaveBeenCalledWith("Conectado como @ana")

  api.getGitHub.mockResolvedValue(connected)
  renderWithQuery(<ScmSection provider="github" />)
  await userEvent.click(await screen.findByRole("button", { name: "Desconectar" }))
  await waitFor(() => expect(api.disconnectGitHub).toHaveBeenCalled())
})

it("avisa quando o servidor recusa o token", async () => {
  api.getGitHub.mockResolvedValue({ configured: false, baseUrl: "https://github.com", username: "" })
  api.connectGitHub.mockRejectedValue(new Error("o GitHub recusou o token"))
  renderWithQuery(<ScmSection provider="github" />)
  await userEvent.type(await screen.findByLabelText("Token de acesso pessoal"), "ruim")
  await userEvent.click(screen.getByRole("button", { name: "Conectar" }))
  await waitFor(() => expect(toast.error).toHaveBeenCalled())
  expect(api.connectGitHub).toHaveBeenCalledWith("https://github.com", "ruim")
})

it("avisa quando não consegue ler a conexão", async () => {
  api.getGitHub.mockRejectedValue(new Error("fora do ar"))
  renderWithQuery(<ScmSection provider="github" />)
  expect(await screen.findByText(/a conexão/)).toBeTruthy()
})

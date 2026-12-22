import { screen, waitFor, within } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { beforeEach, expect, it, vi } from "vitest"

import { ApiError } from "@/lib/api/types"
import { account, PERSONAL_ACCOUNT, renderWithQuery } from "@/test/render"
import { ConnectionsSection } from "./connections-section"

const { api, toast } = vi.hoisted(() => ({
  api: {
    listConnections: vi.fn(),
    listConnectionServers: vi.fn(),
    createConnection: vi.fn(),
    updateConnection: vi.fn(),
    deleteConnection: vi.fn(),
    getConnectionPermissions: vi.fn(),
    getConnectionUsage: vi.fn(),
  },
  toast: { success: vi.fn(), error: vi.fn() },
}))
vi.mock("@/lib/api", () => ({ api }))
vi.mock("sonner", () => ({ toast }))

const links = { onShowSandbox: vi.fn(), onOpenAutomation: vi.fn() }
const show = () => renderWithQuery(<ConnectionsSection {...links} />)

beforeEach(() => {
  vi.clearAllMocks()
  api.listConnections.mockResolvedValue([account(), PERSONAL_ACCOUNT])
  api.listConnectionServers.mockResolvedValue([
    { provider: "gitlab", name: "GitLab", baseUrl: "https://gitlab.example.com" },
    { provider: "github", name: "GitHub", baseUrl: "https://github.com" },
  ])
  api.createConnection.mockResolvedValue(PERSONAL_ACCOUNT)
  api.updateConnection.mockResolvedValue(account())
  api.deleteConnection.mockResolvedValue(undefined)
  api.getConnectionUsage.mockResolvedValue({ sandboxes: [], triggers: [] })
  api.getConnectionPermissions.mockResolvedValue({
    kind: "fine-grained",
    permissions: [
      { key: "contents", state: "granted", detail: "Leitura e escrita em dono/api." },
      { key: "issues", state: "missing", detail: "Falta leitura e escrita em dono/api." },
      { key: "boards", state: "unknown", detail: "Use um token clássico com o escopo project." },
      { key: "novidade", state: "granted", detail: "Chave que a interface não conhece." },
    ],
  })
})

it("sem contas, pede só o necessário e conecta", async () => {
  api.listConnections.mockResolvedValue([])
  show()
  const form = within(await screen.findByRole("form", { name: "Conectar conta" }))
  for (const label of ["Nome", "Preferida em (opcional)", "Usar como padrão neste servidor"]) {
    expect(form.queryByLabelText(label), label).toBeNull()
  }
  expect(form.queryByRole("button", { name: "Cancelar" })).toBeNull()
  await waitFor(() =>
    expect(form.getByLabelText("Endereço")).toHaveAttribute("placeholder", "https://gitlab.example.com")
  )
  expect(form.getByRole("button", { name: "Conectar" })).toBeDisabled()
  await userEvent.click(form.getByLabelText("Servidor"))
  await userEvent.click(await screen.findByRole("option", { name: "GitHub" }))
  expect(form.getByLabelText("Endereço")).toHaveAttribute("placeholder", "https://github.com")
  expect(form.getByText(/Fine-grained tokens/)).toBeInTheDocument()
  await userEvent.type(form.getByLabelText("Token de acesso pessoal"), " github_pat_x {Enter}")
  await waitFor(() => expect(toast.success).toHaveBeenCalledWith("Conectado como @ana-pessoal"))
  expect(api.createConnection).toHaveBeenCalledWith({
    provider: "github",
    token: "github_pat_x",
    baseUrl: undefined,
    name: undefined,
    scopes: [],
    default: false,
  })
})

it("com uma conta só, mostra o que o token permite e nada sobre padrão", async () => {
  api.listConnections.mockResolvedValue([account({ provider: "github", baseUrl: "https://github.com" })])
  show()
  expect(await screen.findByText("Mover cartões no GitHub Projects")).toBeInTheDocument()
  expect(api.getConnectionPermissions).toHaveBeenCalledWith("con-trabalho")
  expect(screen.getByText(/Token fine-grained, 1 permissão falta/)).toBeInTheDocument()
  expect(screen.getByText("novidade")).toBeInTheDocument()
  const issues = screen.getByText("Falta leitura e escrita em dono/api.").closest("li")!
  expect(within(issues).getByText(": Falta")).toBeInTheDocument()
  expect(screen.queryByText("Padrão")).toBeNull()

  api.getConnectionPermissions.mockRejectedValue(new Error("O GitHub não respondeu"))
  await userEvent.click(screen.getByRole("button", { name: "Conferir de novo" }))
  expect(await screen.findByText(/as permissões: O GitHub não respondeu/)).toBeInTheDocument()
})

it("lista as contas e confere as permissões da que a pessoa abrir", async () => {
  api.listConnections.mockResolvedValue([account({ scopes: ["acme", "acme/web"] }), PERSONAL_ACCOUNT])
  show()
  const [work, personal] = await screen.findAllByRole("listitem")
  expect(within(work).getByText("Padrão")).toBeInTheDocument()
  expect(within(work).getByText("acme, acme/web")).toBeInTheDocument()
  expect(within(personal).getByText("@ana-pessoal")).toBeInTheDocument()
  expect(within(personal).queryByText("Padrão")).toBeNull()
  expect(api.getConnectionPermissions).not.toHaveBeenCalled()
  const toggle = screen.getByRole("button", { name: "Permissões de Pessoal" })
  expect(toggle).toHaveAttribute("aria-expanded", "false")
  await userEvent.click(toggle)
  expect(await screen.findByText("Clonar e enviar branches")).toBeInTheDocument()
  expect(api.getConnectionPermissions).toHaveBeenCalledWith("con-pessoal")
  await userEvent.click(toggle)
  expect(screen.queryByText("Clonar e enviar branches")).toBeNull()
})

it("conecta outra conta com nome, grupos e padrão", async () => {
  api.listConnectionServers.mockResolvedValue([{ provider: "gitlab", name: "GitLab", baseUrl: "https://gitlab.com" }])
  api.createConnection.mockRejectedValueOnce(new Error("o GitLab recusou o token"))
  show()
  await userEvent.click(await screen.findByRole("button", { name: "Conectar outra conta" }))
  const form = within(screen.getByRole("form", { name: "Conectar conta" }))
  await userEvent.type(form.getByLabelText("Token de acesso pessoal"), "glpat-x")
  await userEvent.type(form.getByLabelText("Nome"), "Cliente")
  await userEvent.type(form.getByLabelText("Preferida em (opcional)"), "acme, acme/web")
  await userEvent.click(await form.findByRole("checkbox", { name: "Usar como padrão neste servidor" }))
  await userEvent.click(form.getByRole("button", { name: "Conectar" }))
  await waitFor(() => expect(toast.error).toHaveBeenCalled())
  await userEvent.click(form.getByRole("button", { name: "Conectar" }))
  await waitFor(() => expect(screen.queryByRole("form")).toBeNull())
  expect(api.createConnection).toHaveBeenLastCalledWith(
    expect.objectContaining({ name: "Cliente", scopes: ["acme", "acme/web"], default: true })
  )
  await userEvent.click(screen.getByRole("button", { name: "Conectar outra conta" }))
  expect(screen.getByRole("combobox", { name: "Servidor" })).toHaveFocus()
  await userEvent.click(screen.getByRole("button", { name: "Cancelar" }))
  expect(screen.queryByRole("form")).toBeNull()
  expect(screen.getByRole("button", { name: "Conectar outra conta" })).toHaveFocus()
})

it("edita sem mandar o que não mudou", async () => {
  show()
  await userEvent.click(await screen.findByRole("button", { name: "Editar Pessoal" }))
  const form = within(screen.getByRole("form", { name: "Editar Pessoal" }))
  await userEvent.clear(form.getByLabelText("Nome"))
  expect(form.getByRole("button", { name: "Salvar" })).toBeDisabled()
  await userEvent.type(form.getByLabelText("Nome"), "Minha")
  await userEvent.click(form.getByRole("checkbox", { name: "Usar como padrão neste servidor" }))
  await userEvent.click(form.getByRole("button", { name: "Salvar" }))
  await waitFor(() => expect(toast.success).toHaveBeenCalledWith("Conta alterada"))
  expect(api.updateConnection).toHaveBeenCalledWith("con-pessoal", { name: "Minha", scopes: [], default: true })
  expect(await screen.findByRole("button", { name: "Editar Pessoal" })).toHaveFocus()
})

it("endereço novo exige o token do servidor novo", async () => {
  show()
  await userEvent.click(await screen.findByRole("button", { name: "Editar Trabalho" }))
  const form = within(screen.getByRole("form", { name: "Editar Trabalho" }))
  expect(form.queryByRole("checkbox")).toBeNull()
  await userEvent.clear(form.getByLabelText("Endereço"))
  await userEvent.type(form.getByLabelText("Endereço"), "https://git.example.com")
  expect(form.getByText(/não é enviado a outro endereço/)).toBeInTheDocument()
  expect(form.getByRole("button", { name: "Salvar" })).toBeDisabled()
  await userEvent.type(form.getByLabelText("Token do servidor novo"), "glpat-novo")
  expect(form.getByRole("button", { name: "Salvar" })).toBeEnabled()
})

it("pede confirmação antes de a conta virar outra", async () => {
  api.updateConnection.mockRejectedValueOnce(new Error("fora do ar"))
  api.updateConnection.mockRejectedValue(new ApiError(409, "identity_change", "a conta passaria a ser outra: @bia"))
  show()
  await userEvent.click(await screen.findByRole("button", { name: "Editar Trabalho" }))
  const form = within(screen.getByRole("form", { name: "Editar Trabalho" }))
  await userEvent.type(form.getByLabelText("Novo token (opcional)"), "glpat-bia")
  await userEvent.click(form.getByRole("button", { name: "Salvar" }))
  await waitFor(() => expect(toast.error).toHaveBeenCalledTimes(1))
  await userEvent.click(form.getByRole("button", { name: "Salvar" }))
  let dialog = within(await screen.findByRole("alertdialog"))
  expect(dialog.getByText(/@bia/)).toBeInTheDocument()
  await userEvent.click(dialog.getByRole("button", { name: "Cancelar" }))
  await waitFor(() => expect(screen.queryByRole("alertdialog")).toBeNull())
  expect(api.updateConnection).toHaveBeenCalledTimes(2)

  await userEvent.click(form.getByRole("button", { name: "Salvar" }))
  dialog = within(await screen.findByRole("alertdialog"))
  api.updateConnection.mockResolvedValue(account())
  await userEvent.click(dialog.getByRole("button", { name: "Trocar a identidade" }))
  await waitFor(() => expect(toast.success).toHaveBeenCalledWith("Conta alterada"))
  expect(api.updateConnection).toHaveBeenLastCalledWith(
    "con-trabalho",
    expect.objectContaining({ token: "glpat-bia", confirm: true })
  )
})

it("mostra o que usa a conta antes de apagar", async () => {
  api.getConnectionUsage.mockResolvedValue({
    sandboxes: [{ id: "sbx-1", title: "", repoUrl: "https://gitlab.com/acme/api.git" }],
    triggers: [
      { id: "trg-1", name: "", repoUrl: "https://gitlab.com/acme/web", schedule: false },
      { id: "sch-1", name: "Dependências", repoUrl: "https://gitlab.com/acme/api", schedule: true },
    ],
  })
  show()
  const open = async () => {
    await userEvent.click(await screen.findByRole("button", { name: "Apagar Trabalho" }))
    return within(await screen.findByRole("alertdialog"))
  }
  let dialog = await open()
  await userEvent.click(await dialog.findByRole("button", { name: "api" }))
  expect(links.onShowSandbox).toHaveBeenCalledWith("sbx-1")
  await waitFor(() => expect(screen.queryByRole("alertdialog")).toBeNull())
  dialog = await open()
  await userEvent.click(await dialog.findByRole("button", { name: "Dependências" }))
  expect(links.onOpenAutomation).toHaveBeenCalled()
  await waitFor(() => expect(screen.queryByRole("alertdialog")).toBeNull())
  expect(api.deleteConnection).not.toHaveBeenCalled()
  dialog = await open()
  await userEvent.click(dialog.getByRole("button", { name: "Apagar conta" }))
  await waitFor(() => expect(api.deleteConnection).toHaveBeenCalledWith("con-trabalho"))
})

it("diz quando nada usa a conta e quando não consegue saber", async () => {
  show()
  await userEvent.click(await screen.findByRole("button", { name: "Apagar Pessoal" }))
  expect(await screen.findByText("Nenhuma sandbox ou gatilho usa esta conta.")).toBeInTheDocument()
  await userEvent.click(screen.getByRole("button", { name: "Cancelar" }))
  await waitFor(() => expect(screen.queryByRole("alertdialog")).toBeNull())
  api.getConnectionUsage.mockRejectedValue(new Error("fora do ar"))
  await userEvent.click(screen.getByRole("button", { name: "Apagar Trabalho" }))
  expect(await screen.findByText(/o que usa a conta: fora do ar/)).toBeInTheDocument()
})

it("avisa quando não consegue ler as contas", async () => {
  api.listConnections.mockRejectedValue(new Error("fora do ar"))
  show()
  expect(await screen.findByText(/as contas: fora do ar/)).toBeInTheDocument()
  expect(screen.queryByRole("form")).toBeNull()
})

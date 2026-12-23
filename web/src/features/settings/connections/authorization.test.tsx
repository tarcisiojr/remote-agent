import { screen, waitFor, within } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { beforeEach, expect, it, vi } from "vitest"

import { ApiError, type ConnectionOptions } from "@/lib/api/types"
import { account, renderWithQuery } from "@/test/render"
import { rowAction } from "@/test/row-menu"
import { ConnectionsSection } from "./connections-section"

const { api, toast, leaveTo } = vi.hoisted(() => ({
  api: {
    listConnections: vi.fn(),
    listTeamAccounts: vi.fn(),
    getConnectionOptions: vi.fn(),
    startAuthorization: vi.fn(),
    getAuthorization: vi.fn(),
    confirmAuthorization: vi.fn(),
    cancelAuthorization: vi.fn(),
    createConnection: vi.fn(),
    deleteConnection: vi.fn(),
    getConnectionPermissions: vi.fn(),
    getConnectionUsage: vi.fn(),
    searchRepositories: vi.fn(),
  },
  toast: { success: vi.fn(), error: vi.fn(), warning: vi.fn() },
  leaveTo: vi.fn(),
}))
vi.mock("@/lib/api", () => ({ api }))
vi.mock("@/lib/leave-to", () => ({ leaveTo }))
vi.mock("sonner", () => ({ toast }))

const GITLAB = { id: "app-gl", provider: "gitlab" as const, baseUrl: "https://gitlab.com" }
const GITHUB = {
  id: "app-gh",
  provider: "github" as const,
  baseUrl: "https://github.com",
  installUrl: "https://github.com/apps/acme/installations/new",
}
const options = (over: Partial<ConnectionOptions> = {}): ConnectionOptions => ({
  items: [
    { provider: "gitlab", name: "GitLab", baseUrl: "https://gitlab.com" },
    { provider: "github", name: "GitHub", baseUrl: "https://github.com" },
  ],
  apps: [GITLAB, GITHUB],
  tokensOff: false,
  ...over,
})
const authorized = account({ auth: "oauth" })
const PAGE = "https://gitlab.com/oauth/authorize?state=x"

const show = (search = "") => {
  window.history.replaceState(null, "", `/${search}`)
  return renderWithQuery(<ConnectionsSection onShowSandbox={vi.fn()} onOpenAutomation={vi.fn()} />)
}
const connectForm = async () => within(await screen.findByRole("form", { name: "Conectar conta" }))

beforeEach(() => {
  vi.resetAllMocks()
  api.listConnections.mockResolvedValue([])
  api.getConnectionOptions.mockResolvedValue(options())
  api.startAuthorization.mockResolvedValue({ url: PAGE })
  api.getConnectionPermissions.mockResolvedValue({ kind: "OAuth", permissions: [] })
  api.getConnectionUsage.mockResolvedValue({ sandboxes: [], triggers: [] })
  api.searchRepositories.mockResolvedValue({ items: [], nextPage: null })
})

it("com aplicação no servidor, a pessoa conecta sem ver um campo de token", async () => {
  show()
  const form = await connectForm()
  const go = await form.findByRole("button", { name: "Conectar no GitLab" })
  expect(form.queryByLabelText("Token de acesso pessoal")).toBeNull()
  expect(form.getByText("write_repository")).toBeInTheDocument()
  await userEvent.click(go)
  await waitFor(() => expect(leaveTo).toHaveBeenCalledWith(PAGE))
  expect(api.startAuthorization).toHaveBeenCalledWith({
    appId: "app-gl",
    name: undefined,
    scopes: [],
    default: false,
    repositories: { all: true, only: [] },
  })
})

it("no GitHub, mostra onde instalar o App", async () => {
  show()
  const form = await connectForm()
  await form.findByRole("button", { name: "Conectar no GitLab" })
  await userEvent.click(form.getByLabelText("Servidor"))
  await userEvent.click(await screen.findByRole("option", { name: "GitHub" }))
  expect(form.getByRole("button", { name: "Conectar no GitHub" })).toBeEnabled()
  // Um servidor próprio não é o da aplicação: volta a ser por token.
  expect(form.getByRole("link", { name: /Instalar o App/ })).toHaveAttribute("href", GITHUB.installUrl)
  await userEvent.type(form.getByLabelText("Endereço"), "https://github.example.com")
  expect(form.getByLabelText("Token de acesso pessoal")).toBeInTheDocument()
})

it("ainda dá para usar um token, se a organização deixa", async () => {
  show()
  const form = await connectForm()
  await userEvent.click(await form.findByRole("button", { name: "Usar um token pessoal" }))
  expect(form.getByRole("button", { name: "Conectar" })).toBeDisabled()
  expect(form.getByLabelText("Token de acesso pessoal")).toBeInTheDocument()
  await userEvent.click(form.getByRole("button", { name: "Autorizar no GitLab, sem token" }))
  expect(form.getByRole("button", { name: "Conectar no GitLab" })).toBeEnabled()
})

it("sem token permitido, só a aplicação; sem ela, diz onde dá para conectar", async () => {
  api.getConnectionOptions.mockResolvedValue(options({ tokensOff: true, apps: [GITLAB] }))
  show()
  const form = await connectForm()
  await form.findByRole("button", { name: "Conectar no GitLab" })
  expect(form.queryByRole("button", { name: "Usar um token pessoal" })).toBeNull()
  await userEvent.click(form.getByLabelText("Servidor"))
  await userEvent.click(await screen.findByRole("option", { name: "GitHub" }))
  expect(form.getByText(/Dá para conectar em GitLab em gitlab.com/)).toBeInTheDocument()
  expect(form.queryByLabelText("Token de acesso pessoal")).toBeNull()
  expect(form.getByRole("button", { name: "Conectar" })).toBeDisabled()
})

it("sem aplicação nenhuma e sem token, manda falar com quem administra", async () => {
  api.getConnectionOptions.mockResolvedValue(options({ tokensOff: true, apps: [] }))
  show()
  expect(await screen.findByText(/Peça a quem administra a plataforma/)).toBeInTheDocument()
})

it("diz quando não conseguiu abrir o servidor", async () => {
  api.startAuthorization.mockRejectedValue(new Error("fora do ar"))
  show()
  await userEvent.click(await (await connectForm()).findByRole("button", { name: "Conectar no GitLab" }))
  await waitFor(() => expect(toast.error).toHaveBeenCalled())
  expect(leaveTo).not.toHaveBeenCalled()
})

it("a conta que parou diz por quê e conecta de novo, a mesma", async () => {
  api.listConnections.mockResolvedValue([account({ auth: "oauth", reconnect: "refused" })])
  show()
  expect(await screen.findByText(/O GitLab não renovou o acesso/)).toBeInTheDocument()
  // Conferir as permissões de um acesso que acabou só mostraria um erro.
  expect(api.getConnectionPermissions).not.toHaveBeenCalled()
  await userEvent.click(await screen.findByRole("button", { name: "Conectar de novo" }))
  await waitFor(() => expect(api.startAuthorization).toHaveBeenCalledWith({ connectionId: "con-trabalho" }))
  expect(leaveTo).toHaveBeenCalledWith(PAGE)
})

it("sem a aplicação, a conta que parou aceita um token, se a organização deixa", async () => {
  api.listConnections.mockResolvedValue([account({ auth: "oauth", reconnect: "app_gone" })])
  api.getConnectionOptions.mockResolvedValue(options({ apps: [] }))
  const { unmount } = show()
  await userEvent.click(await screen.findByRole("button", { name: "Usar um token pessoal" }))
  expect(screen.getByLabelText("Token no lugar da autorização")).toBeInTheDocument()
  unmount()
  api.getConnectionOptions.mockResolvedValue(options({ apps: [], tokensOff: true }))
  show()
  expect(await screen.findByText(/cadastre a aplicação deste servidor em Acesso/)).toBeInTheDocument()
})

it("uma conta de token passa a usar a autorização sem deixar de ser a mesma", async () => {
  api.listConnections.mockResolvedValue([account()])
  show()
  await userEvent.click(await screen.findByRole("button", { name: "Editar Trabalho" }))
  const form = within(screen.getByRole("form", { name: "Editar Trabalho" }))
  expect(form.getByLabelText("Novo token (opcional)")).toBeInTheDocument()
  await userEvent.click(await form.findByRole("button", { name: "Autorizar no GitLab" }))
  await waitFor(() => expect(api.startAuthorization).toHaveBeenCalledWith({ connectionId: "con-trabalho" }))
})

it("na conta autorizada, o token só aparece se a pessoa pedir", async () => {
  api.listConnections.mockResolvedValue([authorized])
  show()
  await userEvent.click(await screen.findByRole("button", { name: "Editar Trabalho" }))
  const form = within(screen.getByRole("form", { name: "Editar Trabalho" }))
  expect(await form.findByRole("button", { name: "Autorizar de novo" })).toBeInTheDocument()
  expect(form.queryByLabelText("Endereço")).toBeNull()
  await userEvent.click(form.getByRole("button", { name: "Usar um token pessoal" }))
  expect(form.getByLabelText("Token no lugar da autorização")).toBeInTheDocument()
})

it.each([
  ["revoked", "success", "Conta apagada, e o acesso no GitLab, revogado"],
  ["failed", "warning", "Conta apagada, mas o GitLab não confirmou a revogação"],
] as const)("ao apagar, diz o que houve no servidor: %s", async (revocation, kind, message) => {
  api.listConnections.mockResolvedValue([authorized])
  api.deleteConnection.mockResolvedValue({ revocation })
  show()
  await screen.findByText("Trabalho")
  await rowAction("Trabalho", "Apagar")
  expect(screen.getByText(/é revogado no servidor, se ele responder/)).toBeInTheDocument()
  await userEvent.click(screen.getByRole("button", { name: "Apagar conta" }))
  await waitFor(() => expect(toast[kind].mock.lastCall?.[0]).toBe(message))
})

it("de volta do servidor, avisa que conectou e limpa o endereço", async () => {
  const only = account({ auth: "oauth", repositories: { all: false, only: [] } })
  api.listConnections.mockResolvedValue([only])
  api.getAuthorization.mockResolvedValue({ state: "connected", connection: only })
  show("?connection=aut-1")
  await waitFor(() => expect(toast.success).toHaveBeenCalledWith("Conectado como @ana", expect.anything()))
  expect(api.getAuthorization).toHaveBeenCalledWith("aut-1")
  expect(window.location.search).toBe("")
})

it("a troca de usuário só vale depois de confirmada", async () => {
  const message = "a conta passaria a ser @bia em https://gitlab.com."
  api.listConnections.mockResolvedValue([authorized])
  api.getAuthorization.mockResolvedValue({ state: "confirm", message })
  api.confirmAuthorization.mockResolvedValue({ state: "connected", connection: { ...authorized, username: "bia" } })
  show("?connection=aut-1")
  const dialog = within(await screen.findByRole("alertdialog"))
  expect(dialog.getByText(/passaria a ser @bia/)).toBeInTheDocument()
  await userEvent.click(dialog.getByRole("button", { name: "Trocar a identidade" }))
  await waitFor(() => expect(toast.success).toHaveBeenCalledWith("Conectado como @bia", expect.anything()))
  expect(api.cancelAuthorization).not.toHaveBeenCalled()
})

it("se a troca falha, pergunta de novo", async () => {
  api.listConnections.mockResolvedValue([authorized])
  api.getAuthorization.mockResolvedValue({ state: "confirm", message: "passaria a ser @bia" })
  api.confirmAuthorization.mockRejectedValue(new Error("fora do ar"))
  show("?connection=aut-1")
  await userEvent.click(await screen.findByRole("button", { name: "Trocar a identidade" }))
  await waitFor(() => expect(toast.error).toHaveBeenCalled())
  expect(await screen.findByRole("alertdialog")).toBeInTheDocument()
  expect(api.cancelAuthorization).not.toHaveBeenCalled()
})

it("quem desiste da troca fica com a conta como estava", async () => {
  api.listConnections.mockResolvedValue([authorized])
  api.getAuthorization.mockResolvedValue({ state: "confirm", message: "passaria a ser @bia" })
  api.cancelAuthorization.mockResolvedValue(undefined)
  show("?connection=aut-1")
  await userEvent.click(await screen.findByRole("button", { name: "Cancelar" }))
  expect(await screen.findByText(/Você desistiu da troca/)).toBeInTheDocument()
  expect(api.cancelAuthorization).toHaveBeenCalledWith("aut-1")
  expect(api.confirmAuthorization).not.toHaveBeenCalled()
})

it.each([
  ["?connection_error=other", /outra pessoa, e foi recusada/],
  ["?connection_error=<script>", /venceu ou já foi usada/],
])("diz por que a volta não valeu: %s", async (search, message) => {
  show(search)
  expect(await screen.findByText(message)).toBeInTheDocument()
  expect(api.getAuthorization).not.toHaveBeenCalled()
})

it("diz por que a autorização falhou", async () => {
  api.getAuthorization.mockResolvedValueOnce({ state: "failed", message: "Você não autorizou o acesso." })
  const { unmount } = show("?connection=aut-1")
  expect(await screen.findByText("Você não autorizou o acesso.")).toBeInTheDocument()
  unmount()
  api.getAuthorization.mockRejectedValue(new ApiError(410, "authorization_expired", "Esta autorização venceu."))
  show("?connection=aut-2")
  expect(await screen.findByText("Esta autorização venceu.")).toBeInTheDocument()
})

it("na volta, abre a escolha de repositórios mesmo com a conta já na lista", async () => {
  const added = account({ auth: "oauth", repositories: { all: false, only: [] } })
  let finish: (result: unknown) => void = () => {}
  api.listConnections.mockResolvedValue([added])
  api.getAuthorization.mockReturnValue(new Promise((resolve) => (finish = resolve)))
  show("?connection=aut-1")
  expect(await screen.findByRole("button", { name: `Repositórios de ${added.name}` })).toBeInTheDocument()
  finish({ state: "connected", connection: added })
  expect(await screen.findByLabelText("Adicionar repositório ou grupo")).toBeInTheDocument()
})

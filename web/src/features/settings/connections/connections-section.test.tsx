import { screen, waitFor, within } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { beforeEach, expect, it, vi } from "vitest"

import { ApiError } from "@/lib/api/types"
import { account, PERSONAL_ACCOUNT, renderWithQuery, TEAM_WEB } from "@/test/render"
import { rowAction } from "@/test/row-menu"
import { ConnectionsSection } from "./connections-section"

const { api, toast } = vi.hoisted(() => ({
  api: {
    listConnections: vi.fn(),
    listTeamAccounts: vi.fn(),
    getConnectionOptions: vi.fn(),
    createConnection: vi.fn(),
    updateConnection: vi.fn(),
    deleteConnection: vi.fn(),
    getConnectionPermissions: vi.fn(),
    getConnectionUsage: vi.fn(),
    getConnectionImpact: vi.fn(),
    searchRepositories: vi.fn(),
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
  api.getConnectionOptions.mockResolvedValue({
    items: [
      { provider: "gitlab", name: "GitLab", baseUrl: "https://gitlab.example.com" },
      { provider: "github", name: "GitHub", baseUrl: "https://github.com" },
    ],
    apps: [],
    tokensOff: false,
  })
  api.createConnection.mockResolvedValue(PERSONAL_ACCOUNT)
  api.updateConnection.mockResolvedValue(account())
  api.deleteConnection.mockResolvedValue(undefined)
  api.getConnectionUsage.mockResolvedValue({ sandboxes: [], triggers: [] })
  api.getConnectionImpact.mockResolvedValue({ sandboxes: [], triggers: [] })
  api.searchRepositories.mockResolvedValue({ items: [], nextPage: null })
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
  expect(api.createConnection).toHaveBeenCalledWith(
    {
      provider: "github",
      token: "github_pat_x",
      baseUrl: undefined,
      name: undefined,
      scopes: [],
      default: false,
      repositories: { all: true, only: [] },
    },
    undefined
  )
})

it("com uma conta só, mostra o que o token permite e nada sobre padrão", async () => {
  api.listConnections.mockResolvedValue([account({ provider: "github", baseUrl: "https://github.com" })])
  show()
  expect(await screen.findByText("Mover cartões no GitHub Projects")).toBeInTheDocument()
  expect(api.getConnectionPermissions).toHaveBeenCalledWith("con-trabalho", undefined)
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
  expect(api.getConnectionPermissions).toHaveBeenCalledWith("con-pessoal", undefined)
  await userEvent.click(toggle)
  expect(screen.queryByText("Clonar e enviar branches")).toBeNull()
})

it("conecta outra conta com nome, grupos e padrão", async () => {
  api.getConnectionOptions.mockResolvedValue({
    items: [{ provider: "gitlab", name: "GitLab", baseUrl: "https://gitlab.com" }],
    apps: [],
    tokensOff: false,
  })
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
    expect.objectContaining({ name: "Cliente", scopes: ["acme", "acme/web"], default: true }),
    undefined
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
  expect(api.updateConnection).toHaveBeenCalledWith(
    "con-pessoal",
    { name: "Minha", scopes: [], default: true },
    undefined
  )
  expect(await screen.findByRole("button", { name: "Editar Pessoal" })).toHaveFocus()
})

it("endereço novo exige o token do servidor novo", async () => {
  show()
  await userEvent.click(await screen.findByRole("button", { name: "Editar Trabalho" }))
  const form = within(screen.getByRole("form", { name: "Editar Trabalho" }))
  expect(form.queryByRole("checkbox")).toBeNull()
  await userEvent.clear(form.getByLabelText("Endereço"))
  await userEvent.type(form.getByLabelText("Endereço"), "https://git.example.com")
  expect(form.getByText(/não vale em outro endereço/)).toBeInTheDocument()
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
    expect.objectContaining({ token: "glpat-bia", confirm: true }),
    undefined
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
    await rowAction("Trabalho", "Apagar")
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
  await waitFor(() => expect(api.deleteConnection).toHaveBeenCalledWith("con-trabalho", undefined))
})

it("diz quando nada usa a conta e quando não consegue saber", async () => {
  show()
  await rowAction("Pessoal", "Apagar")
  expect(await screen.findByText("Nenhuma sandbox ou gatilho usa esta conta.")).toBeInTheDocument()
  await userEvent.click(screen.getByRole("button", { name: "Cancelar" }))
  await waitFor(() => expect(screen.queryByRole("alertdialog")).toBeNull())
  api.getConnectionUsage.mockRejectedValue(new Error("fora do ar"))
  await rowAction("Trabalho", "Apagar")
  expect(await screen.findByText(/o que usa a conta: fora do ar/)).toBeInTheDocument()
})

it("avisa quando não consegue ler as contas", async () => {
  api.listConnections.mockRejectedValue(new Error("fora do ar"))
  show()
  expect(await screen.findByText(/as contas: fora do ar/)).toBeInTheDocument()
  expect(screen.queryByRole("form")).toBeNull()
})

const repo = (name: string, allowed = true) => ({ name, url: `https://${name}`, allowed })
const only = (...entries: string[]) => ({ all: false, only: entries })
const ENTRY = "Adicionar repositório ou grupo"
const KIND = "Repositórios em que os agentes trabalham"

it("conta nova com lista nasce fechada e já abre a escolha", async () => {
  const created = account({ id: "con-nova", repositories: only() })
  api.listConnections.mockResolvedValueOnce([]).mockResolvedValue([created])
  api.createConnection.mockResolvedValue(created)
  api.searchRepositories.mockResolvedValue({
    items: [repo("gitlab.com/acme/api"), repo("gitlab.com/acme/web")],
    nextPage: null,
  })
  show()
  const form = within(await screen.findByRole("form", { name: "Conectar conta" }))
  await userEvent.click(form.getByLabelText(KIND))
  await userEvent.click(await screen.findByRole("option", { name: "Só os que eu escolher" }))
  expect(form.getByText(/Até lá, nenhum é liberado/)).toBeInTheDocument()
  await userEvent.type(form.getByLabelText("Token de acesso pessoal"), "glpat-x{Enter}")
  const entry = await screen.findByLabelText(ENTRY)
  expect(entry).toHaveFocus()
  expect(api.createConnection).toHaveBeenCalledWith(expect.objectContaining({ repositories: only() }), undefined)
  expect(screen.getByText("Nenhum repositório liberado")).toBeInTheDocument()
  expect(screen.getByText(/Repositórios públicos do mesmo servidor ainda podem ser lidos/)).toBeInTheDocument()

  await userEvent.type(entry, "acme")
  // O grupo aparece antes dos repositórios dele.
  const group = await screen.findByRole("option", { name: /Grupo inteiro/ })
  expect(screen.getAllByRole("option")[0]).toBe(group)
  await userEvent.click(screen.getByRole("option", { name: "acme/api" }))
  const list = await screen.findByRole("list", { name: "Repositórios da lista" })
  expect(list).toHaveTextContent("gitlab.com/acme/api")
  expect(entry).toHaveValue("")
  // Digitado sem o servidor, vale no da conta; o grupo engloba o repositório.
  await userEvent.type(entry, "acme{Enter}")
  expect(within(list).getAllByRole("listitem")).toHaveLength(1)
  expect(await screen.findByText("Nada do que usa esta conta perde o repositório.")).toBeInTheDocument()
  await userEvent.click(screen.getByRole("button", { name: "Salvar repositórios" }))
  await waitFor(() => expect(toast.success).toHaveBeenCalledWith("Repositórios alterados"))
  expect(api.updateConnection).toHaveBeenCalledWith(
    "con-nova",
    {
      repositories: { ...only("gitlab.com/acme"), previous: only() },
    },
    undefined
  )
  await waitFor(() => expect(screen.queryByLabelText(ENTRY)).toBeNull())
})

it("um termo de busca esquecido não vira um grupo ao salvar", async () => {
  api.listConnections.mockResolvedValue([account({ repositories: only("gitlab.com/acme") })])
  show()
  await userEvent.click(await screen.findByRole("button", { name: "Repositórios de Trabalho" }))
  const entry = await screen.findByLabelText(ENTRY)
  const save = screen.getByRole("button", { name: "Salvar repositórios" })
  for (const term of ["api", "api/"]) {
    await userEvent.clear(entry)
    await userEvent.type(entry, term)
    await userEvent.click(save)
    expect(screen.getByText(`Adicione “${term}” à lista ou limpe o campo antes de salvar.`)).toBeInTheDocument()
    expect(entry).toHaveValue(term)
  }
  expect(api.updateConnection).not.toHaveBeenCalled()
  // Adicionar é dizer que é um grupo.
  await userEvent.click(screen.getByRole("button", { name: "Adicionar" }))
  expect(screen.getByRole("list", { name: "Repositórios da lista" })).toHaveTextContent("gitlab.com/api")
})

it("mostra o que perde o repositório antes de salvar", async () => {
  const two = only("gitlab.com/acme/api", "gitlab.com/acme/web")
  api.listConnections.mockResolvedValue([account({ repositories: two })])
  api.getConnectionImpact.mockRejectedValueOnce(new Error("fora do ar")).mockResolvedValue({
    sandboxes: [{ id: "sbx-1", title: "Corrigir o login", repoUrl: "https://gitlab.com/acme/api" }],
    triggers: [],
  })
  show()
  expect(await screen.findByText("Só em 2 repositórios ou grupos")).toBeInTheDocument()
  await userEvent.click(screen.getByRole("button", { name: "Repositórios de Trabalho" }))
  const save = () => screen.getByRole("button", { name: "Salvar repositórios" })
  expect(save()).toBeDisabled()
  await userEvent.click(screen.getByRole("button", { name: "Tirar gitlab.com/acme/api da lista" }))
  // Sem saber o que para, não salva.
  expect(await screen.findByText("fora do ar")).toBeInTheDocument()
  expect(save()).toBeDisabled()
  await userEvent.click(screen.getByRole("button", { name: "Tirar gitlab.com/acme/web da lista" }))
  expect(screen.getByText("Lista vazia: nenhum repositório é liberado.")).toBeInTheDocument()
  await userEvent.click(await screen.findByRole("button", { name: "Corrigir o login" }))
  expect(links.onShowSandbox).toHaveBeenCalledWith("sbx-1")
  expect(api.getConnectionImpact).toHaveBeenLastCalledWith("con-trabalho", only(), undefined)
  // Reabrir não tira nada de ninguém: não há o que mostrar.
  await userEvent.click(screen.getByLabelText(KIND))
  await userEvent.click(await screen.findByRole("option", { name: "Todos os que a conta alcança" }))
  expect(screen.queryByRole("button", { name: "Corrigir o login" })).toBeNull()
  api.updateConnection.mockRejectedValueOnce(new Error("sem rede"))
  await userEvent.click(save())
  await waitFor(() => expect(toast.error).toHaveBeenCalled())
  expect(api.updateConnection).toHaveBeenCalledWith(
    "con-trabalho",
    {
      repositories: { all: true, only: [], previous: two },
    },
    undefined
  )
  await userEvent.click(screen.getByRole("button", { name: "Cancelar" }))
  expect(screen.queryByLabelText(KIND)).toBeNull()
})

it("servidor novo começa com a lista vazia e pede a escolha", async () => {
  api.listConnections.mockResolvedValue([account({ repositories: only("gitlab.com/acme") })])
  show()
  expect(await screen.findByText("Só em 1 repositório ou grupo")).toBeInTheDocument()
  await userEvent.click(screen.getByRole("button", { name: "Editar Trabalho" }))
  const form = within(screen.getByRole("form", { name: "Editar Trabalho" }))
  await userEvent.clear(form.getByLabelText("Endereço"))
  await userEvent.type(form.getByLabelText("Endereço"), "https://git.example.com")
  expect(form.getByText(/você escolhe os novos depois de salvar/)).toBeInTheDocument()
  await userEvent.type(form.getByLabelText("Token do servidor novo"), "glpat-novo{Enter}")
  await waitFor(() =>
    expect(api.updateConnection).toHaveBeenCalledWith(
      "con-trabalho",
      expect.objectContaining({ repositories: { ...only(), previous: only("gitlab.com/acme") } }),
      undefined
    )
  )
  expect(await screen.findByLabelText(ENTRY)).toBeInTheDocument()
})

it("duplica uma conta sem o token e com os mesmos repositórios", async () => {
  api.listConnections.mockResolvedValue([account({ scopes: ["acme"], repositories: only("gitlab.com/acme") })])
  show()
  await rowAction("Trabalho", "Duplicar")
  const form = within(screen.getByRole("form", { name: "Duplicar Trabalho" }))
  expect(form.getByLabelText("Nome")).toHaveFocus()
  expect(form.getByLabelText("Token de acesso pessoal")).toHaveValue("")
  expect(form.getByRole("button", { name: "Conectar" })).toBeDisabled()
  await userEvent.type(form.getByLabelText("Token de acesso pessoal"), "glpat-x")
  await userEvent.click(form.getByRole("button", { name: "Conectar" }))
  await waitFor(() =>
    expect(api.createConnection).toHaveBeenCalledWith(
      {
        provider: "gitlab",
        token: "glpat-x",
        baseUrl: "https://gitlab.com",
        name: "Trabalho (cópia)",
        scopes: [],
        default: false,
        repositories: only("gitlab.com/acme"),
      },
      undefined
    )
  )
  expect(await screen.findByRole("button", { name: "Mais ações de Trabalho" })).toHaveFocus()
})

it("em outro servidor, a cópia começa sem repositório liberado", async () => {
  api.listConnections.mockResolvedValue([account({ repositories: only("gitlab.com/acme") })])
  show()
  await rowAction("Trabalho", "Duplicar")
  await userEvent.clear(screen.getByLabelText("Endereço"))
  await userEvent.type(screen.getByLabelText("Endereço"), "https://git.example.com")
  await userEvent.type(screen.getByLabelText("Token de acesso pessoal"), "glpat-x{Enter}")
  await waitFor(() =>
    expect(api.createConnection).toHaveBeenCalledWith(
      expect.objectContaining({ baseUrl: "https://git.example.com", repositories: { all: false, only: [] } }),
      undefined
    )
  )
})

it("avisa quem não tem conta de que já pode usar a do time", async () => {
  api.listConnections.mockResolvedValue([])
  api.listTeamAccounts.mockResolvedValue({
    rules: { enabled: true, anyRepo: false },
    items: [{ ...account(), teamId: TEAM_WEB.id }],
  })
  renderWithQuery(<ConnectionsSection {...links} />, { teams: [TEAM_WEB] })
  expect(await screen.findByText(/Você já pode trabalhar nas sandboxes do time Web/)).toBeInTheDocument()
})

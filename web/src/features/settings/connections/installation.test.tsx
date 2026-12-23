import { screen, waitFor, within } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { beforeEach, expect, it, vi } from "vitest"

import type { AppInstallations, Team, TeamAccount } from "@/lib/api"
import { ApiError } from "@/lib/api/types"
import { account, renderWithQuery } from "@/test/render"
import { TeamAccounts } from "../teams/team-accounts"

const { api, toast } = vi.hoisted(() => ({
  api: {
    listTeamAccounts: vi.fn(),
    getConnectionOptions: vi.fn(),
    createConnection: vi.fn(),
    updateConnection: vi.fn(),
    getConnectionPermissions: vi.fn(),
    getConnectionImpact: vi.fn(),
    getConnectionUsage: vi.fn(),
    searchRepositories: vi.fn(),
    listTeamInstallations: vi.fn(),
    listInstallationRepositories: vi.fn(),
    installTeamAccount: vi.fn(),
    reinstallTeamAccount: vi.fn(),
  },
  toast: { success: vi.fn(), error: vi.fn() },
}))
vi.mock("@/lib/api", () => ({ api }))
vi.mock("sonner", () => ({ toast }))

const links = { onShowSandbox: vi.fn(), onOpenAutomation: vi.fn() }
const team = (can = ["team:accounts", "team:accounts_manage", "team:view"]): Team => ({
  id: "team-web",
  name: "Web",
  policy: { maintainersEdit: true },
  members: 3,
  can,
})
const APP: AppInstallations = {
  id: "app-gh",
  provider: "github",
  baseUrl: "https://github.com",
  installUrl: "https://github.com/apps/acme-agentes/installations/new",
  connected: true,
  installations: [
    { id: 7, account: "acme", suspended: false },
    { id: 8, account: "acme-antiga", suspended: true },
  ],
}
const byToken: TeamAccount = {
  ...account({
    id: "con-robo",
    name: "Robô da Web",
    username: "acme-bot",
    provider: "github",
    baseUrl: "https://github.com",
  }),
  teamId: "team-web",
  repositories: { all: false, only: ["github.com/acme/site", "github.com/acme/outro"] },
}
const byApp: TeamAccount = { ...byToken, username: "acme-agentes[bot]", auth: "installation", installationId: 7 }
const answer = (items: TeamAccount[]) =>
  api.listTeamAccounts.mockResolvedValue({ rules: { enabled: true, anyRepo: true }, items })
const apps = (...items: AppInstallations[]) => api.listTeamInstallations.mockResolvedValue({ items })

beforeEach(() => {
  vi.resetAllMocks()
  answer([])
  apps(APP)
  api.getConnectionOptions.mockResolvedValue({
    items: [
      { provider: "gitlab", name: "GitLab", baseUrl: "https://gitlab.com" },
      { provider: "github", name: "GitHub", baseUrl: "https://github.com" },
    ],
    apps: [],
    tokensOff: false,
  })
  api.listInstallationRepositories.mockResolvedValue({ items: ["acme/api", "acme/site"], more: false })
  api.installTeamAccount.mockResolvedValue(byApp)
  api.reinstallTeamAccount.mockResolvedValue(byApp)
  api.searchRepositories.mockResolvedValue({ items: [], nextPage: null })
  api.getConnectionPermissions.mockResolvedValue({ kind: "GitHub App", permissions: [] })
})

async function openNew(user: ReturnType<typeof userEvent.setup>, server = "GitHub") {
  renderWithQuery(<TeamAccounts team={team()} links={links} />)
  await user.click(await screen.findByRole("button", { name: "Cadastrar conta do time" }))
  await user.click(screen.getByLabelText("Servidor"))
  await user.click(await screen.findByRole("option", { name: server }))
  return within(screen.getByRole("form", { name: "Cadastrar conta do time" }))
}

it("cadastra o App instalado nos repositórios escolhidos, sem token", async () => {
  const user = userEvent.setup()
  const form = await openNew(user)
  await user.click(await form.findByRole("checkbox", { name: "acme/api" }))
  expect(form.queryByLabelText(/Token de acesso/)).toBeNull()
  // A lista fechada é a da instalação, mesmo onde a organização aceita "todos".
  expect(form.queryByRole("combobox", { name: /Repositórios/ })).toBeNull()
  expect(form.getByText("1 escolhido.")).toBeInTheDocument()
  await user.click(form.getByRole("button", { name: "Cadastrar conta" }))
  await waitFor(() =>
    expect(api.installTeamAccount).toHaveBeenCalledWith(
      "team-web",
      expect.objectContaining({
        appId: "app-gh",
        installationId: 7,
        repositories: { all: false, only: ["github.com/acme/api"] },
      })
    )
  )
  expect(api.createConnection).not.toHaveBeenCalled()
  expect(toast.success).toHaveBeenCalledWith("Conectado como @acme-agentes[bot]")
})

it("não salva sem repositório, e deixa voltar ao token", async () => {
  const user = userEvent.setup()
  const form = await openNew(user)
  const box = await form.findByRole("checkbox", { name: "acme/site" })
  expect(form.getByRole("button", { name: "Cadastrar conta" })).toBeDisabled()
  await user.click(box)
  await user.click(box)
  expect(form.getByText("Escolha pelo menos um.")).toBeInTheDocument()
  expect(form.getByRole("button", { name: "Cadastrar conta" })).toBeDisabled()
  await user.click(form.getByRole("button", { name: "Usar um token no lugar do App" }))
  expect(form.getByLabelText("Token de acesso da conta do time")).toBeInTheDocument()
  await user.click(form.getByRole("button", { name: "Usar o GitHub App instalado" }))
  expect(await form.findByRole("checkbox", { name: "acme/site" })).toBeInTheDocument()
})

it("filtra uma lista longa sem enviar o formulário e avisa que há mais", async () => {
  const many = Array.from({ length: 12 }, (_, i) => `acme/servico-${i}`)
  api.listInstallationRepositories.mockResolvedValue({ items: many, more: true })
  const user = userEvent.setup()
  const form = await openNew(user)
  await user.click(await form.findByRole("checkbox", { name: "acme/servico-3" }))
  await user.type(form.getByLabelText("Filtrar repositórios"), "servico-11{Enter}")
  expect(api.installTeamAccount).not.toHaveBeenCalled()
  expect(form.getAllByRole("checkbox")).toHaveLength(1)
  expect(form.getByText(/1 escolhido\. A lista é longa/)).toBeInTheDocument()
  await user.type(form.getByLabelText("Filtrar repositórios"), "x")
  expect(form.getByText("Nenhum com este nome.")).toBeInTheDocument()
})

it("diz o que falta: a conta da pessoa, a instalação ou a administração", async () => {
  const user = userEvent.setup()
  apps({ ...APP, connected: false, installations: [] })
  const form = await openNew(user)
  expect(await form.findByText(/Conecte antes a sua conta/)).toBeInTheDocument()
})

it("sem instalação, leva à página do App", async () => {
  const user = userEvent.setup()
  apps({ ...APP, installations: [] })
  const form = await openNew(user)
  expect(await form.findByRole("link", { name: /Instalar o App/ })).toHaveAttribute("href", APP.installUrl)
})

it("diz quando a pessoa não administra nada ali, e tenta de novo quando não carrega", async () => {
  const user = userEvent.setup()
  api.listInstallationRepositories.mockRejectedValueOnce(new Error("sem resposta"))
  const form = await openNew(user)
  api.listInstallationRepositories.mockResolvedValue({ items: [], more: false })
  await user.click(await form.findByRole("button", { name: /Tentar/ }))
  expect(await form.findByText(/Você não administra nenhum repositório/)).toBeInTheDocument()
})

it("com mais de uma instalação, a pessoa escolhe, e a suspensa não pode", async () => {
  apps({ ...APP, installations: [...APP.installations, { id: 9, account: "acme-web", suspended: false }] })
  const user = userEvent.setup()
  const form = await openNew(user)
  await user.click(await form.findByLabelText("Onde o App está instalado"))
  expect(await screen.findByRole("option", { name: /acme-antiga/ })).toHaveAttribute("aria-disabled", "true")
  expect(api.listInstallationRepositories).not.toHaveBeenCalled()
  await user.click(screen.getByRole("option", { name: "acme-web" }))
  await waitFor(() =>
    expect(api.listInstallationRepositories).toHaveBeenCalledWith("team-web", { appId: "app-gh", installationId: 9 })
  )
})

it("no GitLab, pede um token de projeto ou de grupo", async () => {
  const user = userEvent.setup()
  const form = await openNew(user, "GitLab")
  expect(form.getByText(/token de acesso de projeto ou de grupo/)).toBeInTheDocument()
})

it("passa a conta com token para o App, com o que ela já alcança marcado", async () => {
  answer([byToken])
  api.reinstallTeamAccount.mockRejectedValueOnce(new ApiError(409, "identity_change", "A conta mudaria de @acme-bot."))
  const user = userEvent.setup()
  renderWithQuery(<TeamAccounts team={team()} links={links} />)
  await user.click(await screen.findByRole("button", { name: "Editar Robô da Web" }))
  await user.click(await screen.findByRole("button", { name: "Usar o App instalado" }))
  const form = within(await screen.findByRole("form", { name: "GitHub App de Robô da Web" }))
  expect(await form.findByRole("checkbox", { name: "acme/site" })).toBeChecked()
  expect(form.getByRole("checkbox", { name: "acme/api" })).not.toBeChecked()
  expect(form.getByText(/O token dela sai do cofre/)).toBeInTheDocument()
  expect(form.getByText("acme/outro")).toBeInTheDocument()
  await user.click(form.getByRole("button", { name: "Usar o App instalado" }))
  const dialog = within(await screen.findByRole("alertdialog"))
  expect(dialog.getByText(/A conta mudaria de @acme-bot/)).toBeInTheDocument()
  await user.click(dialog.getByRole("button", { name: "Trocar a identidade" }))
  await waitFor(() =>
    expect(api.reinstallTeamAccount).toHaveBeenLastCalledWith("team-web", "con-robo", {
      appId: "app-gh",
      installationId: 7,
      repositories: { all: false, only: ["github.com/acme/site"], previous: byToken.repositories },
      confirm: true,
    })
  )
  expect(toast.success).toHaveBeenCalled()
})

it("na conta pelo App, só entram repositórios inteiros, e o token só aparece se pedirem", async () => {
  answer([byApp])
  const user = userEvent.setup()
  renderWithQuery(<TeamAccounts team={team()} links={links} />)
  expect(await screen.findByText(/GitHub App instalado/)).toBeInTheDocument()
  await user.click(screen.getByRole("button", { name: "Repositórios de Robô da Web" }))
  const field = await screen.findByLabelText("Adicionar repositório")
  await user.type(field, "acme{Enter}")
  expect(await screen.findByText(/Esta conta não aceita grupos/)).toBeInTheDocument()
  await user.click(screen.getByRole("button", { name: "Editar Robô da Web" }))
  expect(screen.queryByLabelText("Token no lugar do App")).toBeNull()
  await user.click(screen.getByRole("button", { name: "Usar um token no lugar do App" }))
  expect(screen.getByLabelText("Token no lugar do App")).toBeInTheDocument()
})

it.each([
  ["suspended", /foi suspensa/],
  ["removed", /foi desinstalado/],
  ["renamed", /mudou de nome/],
  ["app_gone", /foi apagada/],
  ["restored", /voltou de um backup/],
] as const)("a conta parada (%s) diz por quê, e quem cuida dela confirma", async (reconnect, why) => {
  answer([{ ...byApp, reconnect }])
  const user = userEvent.setup()
  renderWithQuery(<TeamAccounts team={team()} links={links} />)
  expect(await screen.findByText(why)).toBeInTheDocument()
  await user.click(screen.getByRole("button", { name: "Confirmar a instalação" }))
  const form = within(await screen.findByRole("form", { name: "GitHub App de Robô da Web" }))
  await waitFor(() => expect(form.getByRole("button", { name: "Confirmar instalação" })).toBeEnabled())
  await user.click(form.getByRole("button", { name: "Confirmar instalação" }))
  await waitFor(() => expect(api.reinstallTeamAccount).toHaveBeenCalled())
  expect(api.reinstallTeamAccount.mock.calls[0][2]).not.toHaveProperty("confirm")
})

it("o membro vê o motivo da parada, sem ação", async () => {
  answer([{ ...byApp, reconnect: "suspended" }])
  renderWithQuery(<TeamAccounts team={team(["team:accounts", "team:view"])} links={links} />)
  expect(await screen.findByText(/até um maintainer confirmar a instalação/)).toBeInTheDocument()
  expect(screen.queryByRole("button")).toBeNull()
})

it("sem a chave do App, diz a quem pedir; e mostra a recusa do servidor", async () => {
  answer([{ ...byApp, reconnect: "app_gone" }])
  apps()
  const user = userEvent.setup()
  const view = renderWithQuery(<TeamAccounts team={team()} links={links} />)
  await user.click(await screen.findByRole("button", { name: "Confirmar a instalação" }))
  expect(await screen.findByText(/não tem a chave privada cadastrada/)).toBeInTheDocument()
  await user.click(screen.getByRole("button", { name: "Cancelar" }))
  view.unmount()

  apps(APP)
  api.reinstallTeamAccount.mockRejectedValue(new ApiError(409, "conflict", "a lista mudou"))
  renderWithQuery(<TeamAccounts team={team()} links={links} />)
  await user.click(await screen.findByRole("button", { name: "Confirmar a instalação" }))
  await waitFor(() => expect(screen.getByRole("button", { name: "Confirmar instalação" })).toBeEnabled())
  await user.click(screen.getByRole("button", { name: "Confirmar instalação" }))
  await waitFor(() => expect(toast.error).toHaveBeenCalled())
})

// Não ler o App não é o mesmo que não haver um: a tela não muda para o token sozinha.
it("sem saber do App, tenta de novo, e o token só entra se a pessoa pedir", async () => {
  api.listTeamInstallations.mockRejectedValue(new Error("sem resposta"))
  const user = userEvent.setup()
  const form = await openNew(user)
  expect(await form.findByText(/Não foi possível carregar as instalações do App: sem resposta/)).toBeInTheDocument()
  expect(form.queryByLabelText(/Token de acesso/)).toBeNull()
  expect(form.getByRole("button", { name: "Cadastrar conta" })).toBeDisabled()
  await user.click(form.getByRole("button", { name: "Usar um token no lugar do App" }))
  expect(form.getByLabelText(/Token de acesso/)).toBeInTheDocument()
  await user.click(form.getByRole("button", { name: "Usar o GitHub App instalado" }))
  apps(APP)
  await user.click(await form.findByRole("button", { name: "Tentar de novo" }))
  expect(await form.findByRole("checkbox", { name: "acme/api" })).toBeInTheDocument()
})

it("a falha de uma aplicação aparece com o motivo, e não como falta de instalação", async () => {
  apps({ ...APP, installations: [], problem: "github.com respondeu 502" })
  const user = userEvent.setup()
  const form = await openNew(user)
  expect(await form.findByText(/github.com respondeu 502/)).toBeInTheDocument()
  expect(form.queryByText(/ainda não está instalado/)).toBeNull()
  apps(APP)
  await user.click(form.getByRole("button", { name: "Tentar de novo" }))
  expect(await form.findByRole("checkbox", { name: "acme/api" })).toBeInTheDocument()
})

it("na conta parada, a falha não diz que falta a chave; na de token, não some a opção", async () => {
  answer([{ ...byApp, reconnect: "suspended" }])
  api.listTeamInstallations.mockRejectedValue(new Error("sem resposta"))
  const user = userEvent.setup()
  const view = renderWithQuery(<TeamAccounts team={team()} links={links} />)
  await user.click(await screen.findByRole("button", { name: "Confirmar a instalação" }))
  expect(await screen.findByText(/as instalações do App: sem resposta/)).toBeInTheDocument()
  expect(screen.queryByText(/não tem a chave privada/)).toBeNull()
  expect(screen.getByRole("button", { name: "Confirmar instalação" })).toBeDisabled()
  view.unmount()

  answer([byToken])
  renderWithQuery(<TeamAccounts team={team()} links={links} />)
  await user.click(await screen.findByRole("button", { name: "Editar Robô da Web" }))
  expect(await screen.findByText(/as instalações do App: sem resposta/)).toBeInTheDocument()
})

it("com a lista cortada, o que a conta já tinha continua, e a pessoa pode tirar", async () => {
  answer([
    {
      ...byApp,
      repositories: { all: false, only: ["github.com/acme/site", "github.com/acme/outro", "github.com/grupo"] },
    },
  ])
  api.listInstallationRepositories.mockResolvedValue({ items: ["acme/api", "acme/site"], more: true })
  const user = userEvent.setup()
  renderWithQuery(<TeamAccounts team={team()} links={links} />)
  await user.click(await screen.findByRole("button", { name: "Editar Robô da Web" }))
  await user.click(await screen.findByRole("button", { name: "Trocar ou confirmar a instalação" }))
  const form = within(await screen.findByRole("form", { name: "GitHub App de Robô da Web" }))
  expect(await form.findByRole("checkbox", { name: "acme/outro" })).toBeChecked()
  expect(form.getByText(/não apareceram na lista/)).toBeInTheDocument()
  expect(form.getByText("grupo")).toBeInTheDocument() // um grupo sai: não vale numa conta por App
  await user.click(form.getByRole("button", { name: "Salvar" }))
  await waitFor(() => expect(api.reinstallTeamAccount).toHaveBeenCalled())
  expect(api.reinstallTeamAccount.mock.calls[0][2].repositories.only).toEqual([
    "github.com/acme/outro",
    "github.com/acme/site",
  ])
})

it("as permissões dizem quantos repositórios ficaram sem conferir", async () => {
  answer([byApp])
  api.getConnectionPermissions.mockResolvedValue({ kind: "GitHub App", permissions: [], unchecked: 3 })
  const user = userEvent.setup()
  renderWithQuery(<TeamAccounts team={team()} links={links} />)
  await user.click(await screen.findByRole("button", { name: /Permissões/ }))
  expect(await screen.findByText(/3 repositórios das automações não foram conferidos/)).toBeInTheDocument()
})

it("a busca avisa quando a instalação tem repositórios demais", async () => {
  answer([byApp])
  api.searchRepositories.mockResolvedValue({ items: [], nextPage: null, more: true })
  const user = userEvent.setup()
  renderWithQuery(<TeamAccounts team={team()} links={links} />)
  await user.click(await screen.findByRole("button", { name: "Repositórios de Robô da Web" }))
  await user.type(await screen.findByLabelText("Adicionar repositório"), "zzz")
  expect(await screen.findByText(/primeiros mil repositórios/)).toBeInTheDocument()
})

import { useQuery } from "@tanstack/react-query"
import { screen, waitFor, within } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { beforeEach, expect, it, vi } from "vitest"

import type { Team, TeamAccount } from "@/lib/api"
import { ApiError } from "@/lib/api/types"
import { queryKeys } from "@/lib/query-keys"
import { account, renderWithQuery } from "@/test/render"
import { TeamAccounts } from "./team-accounts"

const { api, toast } = vi.hoisted(() => ({
  api: {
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
const team = (p: Partial<Team> = {}): Team => ({
  id: "team-web",
  name: "Web",
  policy: { maintainersEdit: true },
  members: 3,
  can: ["team:accounts", "team:accounts_manage", "team:view"],
  ...p,
})
const member = team({ can: ["team:accounts", "team:view"] })
const robot = (p: Partial<TeamAccount> = {}): TeamAccount => ({
  ...account({ id: "con-robo", name: "Robô da Web", username: "acme-bot" }),
  teamId: "team-web",
  repositories: { all: false, only: ["gitlab.com/acme/site"] },
  ...p,
})
const answer = (items: TeamAccount[], rules = { enabled: true, anyRepo: false }) =>
  api.listTeamAccounts.mockResolvedValue({ rules, items })

beforeEach(() => {
  vi.clearAllMocks()
  answer([])
  api.getConnectionOptions.mockResolvedValue({
    items: [
      { provider: "gitlab", name: "GitLab", baseUrl: "https://gitlab.com" },
      { provider: "github", name: "GitHub", baseUrl: "https://github.com" },
    ],
    apps: [],
    tokensOff: true, // não vale para a conta de um time
  })
  api.searchRepositories.mockResolvedValue({ items: [], nextPage: null })
})

it("o membro vê com o que pode trabalhar, sem nenhuma ação", async () => {
  answer([robot()])
  renderWithQuery(<TeamAccounts team={member} links={links} />)
  expect(await screen.findByText("Robô da Web")).toBeInTheDocument()
  expect(screen.getByText("acme/site")).toBeInTheDocument()
  expect(screen.queryByRole("button")).toBeNull()
  expect(screen.queryByText(/Cadastrada por/)).toBeNull()
})

it("diz quem pode ligar as contas de time, e não oferece cadastrar", async () => {
  answer([], { enabled: false, anyRepo: false })
  const view = renderWithQuery(<TeamAccounts team={team()} links={links} />)
  expect(await screen.findByText(/As contas de time estão desligadas/)).toBeInTheDocument()
  expect(screen.queryByRole("button")).toBeNull()
  view.unmount()

  renderWithQuery(
    <TeamAccounts team={team({ policy: { maintainersEdit: true, noTeamAccounts: true } })} links={links} />
  )
  expect(await screen.findByText(/Este time não usa contas próprias/)).toBeInTheDocument()
})

it("cadastra com a lista fechada, dizendo quem a conta alcança, e já abre a escolha", async () => {
  api.createConnection.mockImplementation(async () => {
    answer([robot({ repositories: { all: false, only: [] }, createdBy: "Ana" })])
    return robot({ repositories: { all: false, only: [] } })
  })
  const user = userEvent.setup()
  renderWithQuery(<TeamAccounts team={team()} links={links} />)
  await user.click(await screen.findByRole("button", { name: "Cadastrar conta do time" }))
  const form = within(await screen.findByRole("form", { name: "Cadastrar conta do time" }))
  expect(form.getByText(/As 3 pessoas deste time, e quem entrar depois/)).toBeInTheDocument()
  // Sem a opção da organização, "todos" nem aparece.
  expect(form.queryByRole("combobox", { name: /Repositórios/ })).toBeNull()
  await user.type(form.getByLabelText("Token de acesso da conta do time"), "glpat-robo")
  await user.click(form.getByRole("button", { name: "Cadastrar conta" }))
  await waitFor(() =>
    expect(api.createConnection).toHaveBeenCalledWith(
      expect.objectContaining({ token: "glpat-robo", repositories: { all: false, only: [] } }),
      "team-web"
    )
  )
  expect(api.createConnection.mock.calls[0][0]).not.toHaveProperty("confirm")
  expect(await screen.findByLabelText("Adicionar repositório ou grupo")).toBeInTheDocument()
  expect(screen.getByText(/Cadastrada por Ana em/)).toBeInTheDocument()
})

it("pede confirmação para pôr no time a conta pessoal de alguém", async () => {
  api.createConnection.mockRejectedValueOnce(
    new ApiError(409, "personal_account", "@ana já é a conta pessoal de alguém.")
  )
  api.createConnection.mockResolvedValue(robot())
  const user = userEvent.setup()
  renderWithQuery(<TeamAccounts team={team()} links={links} />)
  await user.click(await screen.findByRole("button", { name: "Cadastrar conta do time" }))
  await user.type(await screen.findByLabelText("Token de acesso da conta do time"), "glpat-ana")
  await user.click(screen.getByRole("button", { name: "Cadastrar conta" }))
  const dialog = within(await screen.findByRole("alertdialog"))
  expect(dialog.getByText(/@ana já é a conta pessoal de alguém/)).toBeInTheDocument()
  expect(toast.error).not.toHaveBeenCalled()
  await user.click(dialog.getByRole("button", { name: "Cadastrar assim mesmo" }))
  await waitFor(() =>
    expect(api.createConnection).toHaveBeenLastCalledWith(expect.objectContaining({ confirm: true }), "team-web")
  )
})

it("abre a escolha mesmo quando a conta aparece antes de as outras listas recarregarem", async () => {
  const added = robot({ repositories: { all: false, only: [] } })
  api.createConnection.mockImplementation(async () => {
    answer([added])
    return added
  })
  // As contas da pessoa, que o sino acompanha em toda tela.
  let finish: (accounts: never[]) => void = () => {}
  const mine = vi.fn().mockResolvedValueOnce([])
  mine.mockImplementation(() => new Promise((resolve) => (finish = resolve)))
  function Bell() {
    useQuery({ queryKey: queryKeys.connections, queryFn: mine })
    return null
  }
  const user = userEvent.setup()
  renderWithQuery(
    <>
      <Bell />
      <TeamAccounts team={team()} links={links} />
    </>
  )
  await user.click(await screen.findByRole("button", { name: "Cadastrar conta do time" }))
  await user.type(await screen.findByLabelText("Token de acesso da conta do time"), "glpat-robo")
  await user.click(screen.getByRole("button", { name: "Cadastrar conta" }))
  expect(await screen.findByRole("button", { name: "Repositórios de Robô da Web" })).toBeInTheDocument()
  finish([])
  expect(await screen.findByLabelText("Adicionar repositório ou grupo")).toBeInTheDocument()
})

it("muda a lista pela rota do time, sem oferecer todos e dizendo quem ganha acesso", async () => {
  answer([robot()])
  api.updateConnection.mockResolvedValue(robot())
  api.getConnectionImpact.mockResolvedValue({ sandboxes: [], triggers: [] })
  const user = userEvent.setup()
  renderWithQuery(<TeamAccounts team={team()} links={links} />)
  await user.click(await screen.findByRole("button", { name: "Repositórios de Robô da Web" }))
  const form = within(screen.getByRole("form", { name: "Repositórios liberados" }))
  expect(form.queryByRole("combobox", { name: /Repositórios em que/ })).toBeNull()
  expect(form.queryByText(/poderão ler e publicar/)).toBeNull()
  await user.type(form.getByLabelText("Adicionar repositório ou grupo"), "acme/api{Enter}")
  expect(form.getByText(/poderão ler e publicar/)).toBeInTheDocument()
  await waitFor(() => expect(form.getByRole("button", { name: "Salvar repositórios" })).toBeEnabled())
  await user.click(form.getByRole("button", { name: "Salvar repositórios" }))
  await waitFor(() =>
    expect(api.updateConnection).toHaveBeenCalledWith(
      "con-robo",
      {
        repositories: {
          all: false,
          only: ["gitlab.com/acme/site", "gitlab.com/acme/api"],
          previous: { all: false, only: ["gitlab.com/acme/site"] },
        },
      },
      "team-web"
    )
  )
})

it("mostra de quem é o que usa a conta antes de apagar", async () => {
  answer([robot()])
  api.getConnectionUsage.mockResolvedValue({
    sandboxes: [{ id: "sbx-1", title: "Corrigir o login", repoUrl: "https://gitlab.com/acme/site", owner: "Bia" }],
    triggers: [
      { id: "trg-1", name: "Toda manhã", repoUrl: "https://gitlab.com/acme/site", schedule: true, owner: "Caio" },
    ],
  })
  const user = userEvent.setup()
  renderWithQuery(<TeamAccounts team={team()} links={links} />)
  await user.click(await screen.findByRole("button", { name: "Apagar Robô da Web" }))
  const dialog = within(await screen.findByRole("alertdialog"))
  expect(await dialog.findByText("de Bia")).toBeInTheDocument()
  expect(dialog.getByText("de Caio")).toBeInTheDocument()
  expect(dialog.getByText(/até o dono escolher outra conta/)).toBeInTheDocument()
  await user.click(dialog.getByRole("button", { name: "Apagar conta" }))
  await waitFor(() => expect(api.deleteConnection).toHaveBeenCalledWith("con-robo", "team-web"))
  expect(api.getConnectionUsage).toHaveBeenCalledWith("con-robo", "team-web")
})

it("deixa tentar de novo quando a lista não carrega", async () => {
  api.listTeamAccounts.mockRejectedValueOnce(new Error("sem resposta"))
  renderWithQuery(<TeamAccounts team={team()} links={links} />)
  expect(await screen.findByText(/sem resposta/)).toBeInTheDocument()
  answer([robot()])
  await userEvent.click(screen.getByRole("button", { name: /Tentar/ }))
  expect(await screen.findByText("Robô da Web")).toBeInTheDocument()
})

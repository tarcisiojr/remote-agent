import { act, screen, waitFor, within } from "@testing-library/react"
import { focusManager } from "@tanstack/react-query"
import userEvent from "@testing-library/user-event"
import { beforeEach, expect, it, vi, type Mock } from "vitest"

import type { Team } from "@/lib/api"
import { ALL_REPOS } from "@/lib/repo-rule"
import { ApiError } from "@/lib/api/types"
import { ADMIN_CAN, renderWithQuery, TEAM_WEB } from "@/test/render"
import { TeamsSection } from "./teams-section"

const { api, toast } = vi.hoisted(() => ({
  api: {
    getOrganization: vi.fn(),
    setOrganization: vi.fn(),
    listTeams: vi.fn(),
    createTeam: vi.fn(),
    updateTeam: vi.fn(),
    deleteTeam: vi.fn(),
    listTeamMembers: vi.fn(),
    addTeamMember: vi.fn(),
    setTeamMember: vi.fn(),
    removeTeamMember: vi.fn(),
    getOrganizationRepos: vi.fn(),
    setOrganizationRepos: vi.fn(),
    getOrganizationReposImpact: vi.fn(),
    getTeamRepos: vi.fn(),
    setTeamRepos: vi.fn(),
    getTeamReposImpact: vi.fn(),
    listConnections: vi.fn(),
    getTeamProfilePolicy: vi.fn(),
    setTeamProfilePolicy: vi.fn(),
    listTeamAccounts: vi.fn(),
  },
  toast: { success: vi.fn(), error: vi.fn() },
}))
vi.mock("@/lib/api", () => ({ api }))
vi.mock("sonner", () => ({ toast }))

const ALL = ["team:edit", "team:members", "team:view"]
const web = (p: Partial<Team> = {}): Team => ({
  id: "team-web",
  name: "Web",
  policy: { maintainersEdit: true },
  members: 2,
  can: ALL,
  ...p,
})
const links = { onShowSandbox: vi.fn(), onOpenAutomation: vi.fn() }
const admin = { role: "admin" as const, can: ADMIN_CAN }
const SWITCH = "Maintainers agem no que é dos colegas de time"

beforeEach(() => {
  vi.clearAllMocks()
  for (const fn of Object.values(api)) fn.mockResolvedValue(undefined)
  api.getOrganization.mockResolvedValue({ name: "Acme", policy: { maintainersEdit: true } })
  api.listTeams.mockResolvedValue([web()])
  api.getOrganizationRepos.mockResolvedValue({ all: true, only: [] })
  api.getTeamRepos.mockResolvedValue({ all: true, only: [] })
  api.listConnections.mockResolvedValue([])
  api.listTeamMembers.mockResolvedValue([
    { userId: "ana", name: "Ana", email: "ana@example.com", role: "maintainer" },
    { userId: "bia", name: "Bia", email: "bia@example.com", role: "member" },
  ])
})

const openTeam = async () => userEvent.click(await screen.findByRole("button", { name: /^Web/ }))

async function confirm(button: string, action: string) {
  await userEvent.click(screen.getByRole("button", { name: button }))
  const dialog = await screen.findByRole("alertdialog")
  await userEvent.click(within(dialog).getByRole("button", { name: action }))
  await waitFor(() => expect(screen.queryByRole("alertdialog")).toBeNull())
}

it("cria o primeiro time", async () => {
  api.listTeams.mockResolvedValue([])
  renderWithQuery(<TeamsSection {...links} />, admin)
  expect(await screen.findByText(/Nenhum time ainda/)).toBeTruthy()
  await userEvent.click(screen.getByRole("button", { name: "Novo time" }))
  expect(screen.getByRole("button", { name: "Criar time" })).toBeDisabled()
  await userEvent.type(screen.getByLabelText("Nome do time"), " Dados {Enter}")
  await waitFor(() => expect(api.createTeam).toHaveBeenCalledWith("Dados"))
  await waitFor(() => expect(screen.queryByLabelText("Nome do time")).toBeNull())
})

it("cuida dos membros", async () => {
  renderWithQuery(<TeamsSection {...links} />, { ...admin, teams: [{ ...TEAM_WEB, role: "maintainer", can: ALL }] })
  await openTeam()
  await userEvent.click(await screen.findByRole("combobox", { name: "Papel de Bia no time" }))
  await userEvent.click(await screen.findByRole("option", { name: "Maintainer" }))
  await waitFor(() => expect(api.setTeamMember).toHaveBeenCalledWith("team-web", "bia", "maintainer"))

  const email = screen.getByLabelText("E-mail")
  await userEvent.type(email, "leo")
  expect(screen.getByRole("button", { name: "Incluir" })).toBeDisabled()
  await userEvent.type(email, "@example.com{Enter}")
  await waitFor(() => expect(api.addTeamMember).toHaveBeenCalledWith("team-web", "leo@example.com", "member"))
  await waitFor(() => expect(email).toHaveValue(""))

  await confirm("Tirar Bia do time", "Tirar do time")
  await waitFor(() => expect(api.removeTeamMember).toHaveBeenCalledWith("team-web", "bia"))
  await confirm("Tirar Ana do time", "Sair do time")
  await waitFor(() => expect(api.removeTeamMember).toHaveBeenCalledWith("team-web", "ana"))
})

it("quem veio do grupo do provedor só muda por ele, enquanto o grupo responde pela pessoa", async () => {
  api.listTeamMembers.mockResolvedValue([
    { userId: "bia", name: "Bia", email: "bia@example.com", role: "member", fromGroup: true, fixed: true },
    { userId: "caio", name: "Caio", email: "caio@example.com", role: "member", fromGroup: true, fixed: false },
  ])
  renderWithQuery(<TeamsSection {...links} />, { ...admin, teams: [{ ...TEAM_WEB, role: "maintainer", can: ALL }] })
  await openTeam()
  expect(await screen.findByText("pelo grupo")).toBeInTheDocument()
  expect(screen.queryByRole("button", { name: "Tirar Bia do time" })).toBeNull()
  expect(screen.queryByRole("combobox", { name: "Papel de Bia no time" })).toBeNull()
  expect(screen.getByText(/muda de papel ou sai do time pelo grupo/)).toBeInTheDocument()
  expect(screen.getByText("pelo grupo, sem confirmação")).toBeInTheDocument()
  expect(screen.getByRole("button", { name: "Tirar Caio do time" })).toBeInTheDocument()
})

it("diz de que grupos do SCIM a pessoa veio", async () => {
  const bySCIM = { role: "member", fromGroup: true, fixed: true } as const
  api.listTeamMembers.mockResolvedValue([
    { ...bySCIM, userId: "bia", name: "Bia", email: "bia@example.com", via: ["Gestão", "Dados"] },
    { ...bySCIM, userId: "caio", name: "Caio", email: "caio@example.com", via: ["Gestão"] },
  ])
  renderWithQuery(<TeamsSection {...links} />, { teams: [TEAM_WEB] })
  await openTeam()
  expect((await screen.findByText("Gestão, Dados")).parentElement).toHaveTextContent("pelos grupos Gestão, Dados")
  expect(screen.getByText("Gestão").parentElement).toHaveTextContent("pelo grupo Gestão")
})

it("mostra o time a um membro sem deixar mudar nada", async () => {
  api.listTeams.mockResolvedValue([web({ can: ["team:share", "team:view"] })])
  renderWithQuery(<TeamsSection {...links} />, { teams: [TEAM_WEB] })
  expect(await screen.findByText("você é membro · 2 pessoas")).toBeTruthy()
  await openTeam()
  const members = await screen.findByRole("list", { name: "Membros de Web" })
  expect(within(members).getByText("Maintainer")).toBeTruthy()
  expect(screen.getAllByRole("button")).toHaveLength(1)
  expect(screen.queryByRole("switch")).toBeNull()
  expect(screen.queryByLabelText("E-mail")).toBeNull()
})

it("renomeia, restringe e apaga um time", async () => {
  renderWithQuery(<TeamsSection {...links} />, admin)
  await openTeam()
  const name = await screen.findByLabelText("Nome do time")
  await userEvent.clear(name)
  await userEvent.type(name, "Site{Enter}")
  await waitFor(() =>
    expect(api.updateTeam).toHaveBeenCalledWith("team-web", { name: "Site", policy: { maintainersEdit: true } })
  )
  await userEvent.click(screen.getAllByRole("switch", { name: SWITCH })[0])
  await waitFor(() =>
    expect(api.updateTeam).toHaveBeenLastCalledWith("team-web", { name: "Web", policy: { maintainersEdit: false } })
  )
  await userEvent.click(screen.getByRole("switch", { name: "Webhooks levam o que é do time" }))
  await waitFor(() =>
    expect(api.updateTeam).toHaveBeenLastCalledWith("team-web", {
      name: "Web",
      policy: { maintainersEdit: true, noWebhooks: true },
    })
  )
  await userEvent.click(screen.getByRole("button", { name: "Apagar o time Web" }))
  expect((await screen.findByRole("alertdialog")).textContent).toContain("As variáveis do time também são apagadas")
  await userEvent.click(within(screen.getByRole("alertdialog")).getByRole("button", { name: "Apagar time" }))
  await waitFor(() => expect(api.deleteTeam).toHaveBeenCalledWith("team-web"))
})

it("a organização deixa quem move cartões comandar, e o time pode recusar", async () => {
  const label = "Quem move cartões no quadro pode comandar o agente"
  renderWithQuery(<TeamsSection {...links} />, admin)
  await openTeam()
  const [team, organization] = await screen.findAllByRole("switch", { name: label })
  expect(team).toHaveAttribute("aria-disabled", "true")
  expect(organization).not.toBeChecked()
  api.getOrganization.mockResolvedValue({ name: "Acme", policy: { maintainersEdit: true, boardMovers: true } })
  await userEvent.click(organization)
  await waitFor(() =>
    expect(api.setOrganization).toHaveBeenCalledWith({
      name: "Acme",
      policy: { maintainersEdit: true, boardMovers: true },
    })
  )
  await waitFor(() => expect(team).toBeChecked())
  await userEvent.click(team)
  await waitFor(() =>
    expect(api.updateTeam).toHaveBeenLastCalledWith("team-web", {
      name: "Web",
      policy: { maintainersEdit: true, noBoardMovers: true },
    })
  )
})

it("o time não religa o que a organização desligou", async () => {
  api.getOrganization.mockResolvedValue({ name: "Acme", policy: { maintainersEdit: false } })
  renderWithQuery(<TeamsSection {...links} />, admin)
  await openTeam()
  // As contas de time também nascem desligadas na organização.
  expect(await screen.findAllByText(/Desligado para toda a organização/)).toHaveLength(2)
  const [team, organization] = screen.getAllByRole("switch", { name: SWITCH })
  expect(team).toHaveAttribute("aria-disabled", "true")
  expect(team).not.toBeChecked()
  await userEvent.click(organization)
  await waitFor(() =>
    expect(api.setOrganization).toHaveBeenCalledWith({ name: "Acme", policy: { maintainersEdit: true } })
  )
})

it("diz o que falhou", async () => {
  api.addTeamMember.mockRejectedValue(new Error("ninguém com esse e-mail"))
  const view = renderWithQuery(<TeamsSection {...links} />, admin)
  await openTeam()
  await userEvent.type(await screen.findByLabelText("E-mail"), "x@example.com{Enter}")
  await waitFor(() => expect(toast.error).toHaveBeenCalled())
  expect(screen.getByLabelText("E-mail")).toHaveValue("x@example.com")
  view.unmount()

  api.listTeams.mockRejectedValue(new Error("fora do ar"))
  renderWithQuery(<TeamsSection {...links} />, admin)
  expect(await screen.findByText(/os times/)).toBeTruthy()
})

const KIND = "Repositórios em que os agentes trabalham"
const ENTRY = "Adicionar repositório ou grupo"
const only = (...entries: string[]) => ({ all: false, only: entries })

/** O que se salva passa a ser o que se lê. */
function saves(set: Mock, get: Mock) {
  set.mockImplementation(async (...args) => {
    const { all, only } = args.at(-1)
    get.mockResolvedValue({ all, only })
    return { all, only }
  })
}

it("restringe a organização depois de contar o que para", async () => {
  api.getOrganizationReposImpact.mockResolvedValue({ sandboxes: 2, triggers: 1, schedules: 1 })
  saves(api.setOrganizationRepos, api.getOrganizationRepos)
  renderWithQuery(<TeamsSection {...links} />, admin)
  // Quem não restringe nada vê só o campo.
  const kind = await screen.findByLabelText(KIND)
  expect(kind).toHaveTextContent("Todos")
  expect(screen.queryByRole("button", { name: "Salvar repositórios" })).toBeNull()
  await userEvent.click(kind)
  await userEvent.click(await screen.findByRole("option", { name: "Só estes" }))
  const entry = await screen.findByLabelText(ENTRY)
  expect(entry).toHaveFocus()
  await userEvent.type(entry, "acme{Enter}")
  expect(screen.getByText(/Comece pelo servidor/)).toBeInTheDocument()
  await userEvent.clear(entry)
  await userEvent.type(entry, "https://gitlab.example.com/acme.git")
  await userEvent.click(screen.getByRole("button", { name: "Adicionar" }))
  expect(
    await screen.findByText(
      "2 sandboxes, 1 gatilho e 1 tarefa agendada perdem o acesso ao repositório. Nada é apagado."
    )
  ).toBeInTheDocument()
  await userEvent.click(screen.getByRole("button", { name: "Salvar repositórios" }))
  await waitFor(() =>
    expect(api.setOrganizationRepos).toHaveBeenCalledWith({ ...only("gitlab.example.com/acme"), previous: ALL_REPOS })
  )
  await waitFor(() => expect(screen.queryByRole("button", { name: "Salvar repositórios" })).toBeNull())
  expect(screen.getByLabelText(KIND)).toHaveTextContent("Só estes")
})

it("salvar leva o que foi digitado e não adicionado", async () => {
  api.getOrganizationReposImpact.mockResolvedValue({ sandboxes: 2, triggers: 0, schedules: 0 })
  saves(api.setOrganizationRepos, api.getOrganizationRepos)
  renderWithQuery(<TeamsSection {...links} />, admin)
  await userEvent.click(await screen.findByLabelText(KIND))
  await userEvent.click(await screen.findByRole("option", { name: "Só estes" }))
  const entry = await screen.findByLabelText(ENTRY)
  await screen.findByText(/2 sandboxes perdem o acesso/)
  // O que não é uma entrada fica no campo, com o erro, e a lista vazia não é gravada.
  await userEvent.type(entry, "acme")
  const save = screen.getByRole("button", { name: "Salvar repositórios" })
  await userEvent.click(save)
  expect(screen.getByText("Adicione “acme” à lista ou limpe o campo antes de salvar.")).toBeInTheDocument()
  expect(entry).toHaveValue("acme")
  await userEvent.type(entry, "/api")
  await userEvent.click(save)
  expect(screen.getByText(/Comece pelo servidor/)).toBeInTheDocument()
  expect(api.setOrganizationRepos).not.toHaveBeenCalled()
  await userEvent.clear(entry)
  await userEvent.type(entry, "gitlab.com/acme")
  await userEvent.click(save)
  await waitFor(() =>
    expect(api.setOrganizationRepos).toHaveBeenCalledWith({ ...only("gitlab.com/acme"), previous: ALL_REPOS })
  )
  expect(api.setOrganizationRepos).toHaveBeenCalledTimes(1)
})

it("com a lista em vigor, o texto digitado também pode ser salvo ou descartado", async () => {
  api.getTeamReposImpact.mockResolvedValue({ sandboxes: 0, triggers: 0, schedules: 0 })
  api.getTeamRepos.mockResolvedValue(only("gitlab.com/acme"))
  saves(api.setTeamRepos, api.getTeamRepos)
  renderWithQuery(<TeamsSection {...links} />)
  await openTeam()
  const entry = await screen.findByLabelText(ENTRY)
  await userEvent.type(entry, "gitlab.com/outro")
  await userEvent.click(screen.getByRole("button", { name: "Cancelar" }))
  expect(entry).toHaveValue("")
  // O que a lista já alcança não muda nada.
  await userEvent.type(entry, "gitlab.com/acme/api")
  await userEvent.click(screen.getByRole("button", { name: "Salvar repositórios" }))
  expect(entry).toHaveValue("")
  expect(api.setTeamRepos).not.toHaveBeenCalled()
  await userEvent.type(entry, "gitlab.com/outro")
  await userEvent.click(screen.getByRole("button", { name: "Salvar repositórios" }))
  await waitFor(() =>
    expect(api.setTeamRepos).toHaveBeenCalledWith("team-web", {
      ...only("gitlab.com/acme", "gitlab.com/outro"),
      previous: only("gitlab.com/acme"),
    })
  )
})

it("voltar à aba não perde o rascunho", async () => {
  api.getTeamReposImpact.mockResolvedValue({ sandboxes: 0, triggers: 0, schedules: 0 })
  api.getTeamRepos.mockImplementation(async () => only("gitlab.com/acme"))
  renderWithQuery(<TeamsSection {...links} />)
  await openTeam()
  await userEvent.type(await screen.findByLabelText(ENTRY), "gitlab.com/outro{Enter}")
  await userEvent.type(screen.getByLabelText(ENTRY), "gitlab.com/mais")
  const reads = api.getTeamRepos.mock.calls.length
  act(() => {
    focusManager.setFocused(false)
    focusManager.setFocused(true)
  })
  await waitFor(() => expect(api.getTeamRepos.mock.calls.length).toBeGreaterThan(reads))
  await act(async () => {})
  expect(screen.getByText("gitlab.com/outro")).toBeInTheDocument()
  expect(screen.getByLabelText(ENTRY)).toHaveValue("gitlab.com/mais")
})

it("se outra pessoa mudou a lista, avisa e mostra a que vale", async () => {
  api.getTeamReposImpact.mockResolvedValue({ sandboxes: 0, triggers: 0, schedules: 0 })
  api.getTeamRepos.mockResolvedValueOnce(only("gitlab.com/acme")).mockResolvedValue(only())
  api.setTeamRepos.mockRejectedValue(new ApiError(409, "conflict", "a lista de repositórios mudou"))
  renderWithQuery(<TeamsSection {...links} />)
  await openTeam()
  await userEvent.type(await screen.findByLabelText(ENTRY), "gitlab.com/outro{Enter}")
  await userEvent.click(screen.getByRole("button", { name: "Salvar repositórios" }))
  expect(await screen.findByText("Lista vazia: nenhum repositório é liberado.")).toBeInTheDocument()
  expect(toast.error).toHaveBeenCalled()
  expect(screen.queryByRole("button", { name: "Salvar repositórios" })).toBeNull()
})

it("restringe um time e desiste sem salvar", async () => {
  api.getTeamRepos.mockResolvedValue(only("gitlab.com/acme"))
  api.getTeamReposImpact.mockResolvedValue({ sandboxes: 1, triggers: 0, schedules: 0 })
  renderWithQuery(<TeamsSection {...links} />)
  await openTeam()
  await userEvent.click(await screen.findByRole("button", { name: "Tirar gitlab.com/acme da lista" }))
  expect(await screen.findByText("1 sandbox perde o acesso ao repositório. Nada é apagado.")).toBeInTheDocument()
  expect(api.getTeamReposImpact).toHaveBeenCalledWith("team-web", only())
  await userEvent.click(screen.getByRole("button", { name: "Cancelar" }))
  expect(screen.getByText("gitlab.com/acme")).toBeInTheDocument()
  expect(api.setTeamRepos).not.toHaveBeenCalled()
  expect(api.getOrganizationRepos).not.toHaveBeenCalled()
})

it("não mostra lista que não conseguiu ler", async () => {
  api.getTeamRepos.mockRejectedValue(new Error("fora do ar"))
  renderWithQuery(<TeamsSection {...links} />)
  await openTeam()
  expect(await screen.findByText(/os repositórios: fora do ar/)).toBeInTheDocument()
  expect(screen.queryByLabelText(KIND)).toBeNull()
})

it("duplica um time com as regras dele e sem as pessoas", async () => {
  const policy = {
    maintainersEdit: false,
    noWebhooks: true,
    noBoardMovers: true,
    noTeamAccounts: true,
    limits: { idleSuspend: 600 },
    authorship: { commit: false },
    sharing: { watch: false },
    git: { protectDefault: "all" as const, protected: ["release/*"] },
    sandbox: { docker: false },
  }
  api.listTeams.mockResolvedValue([web({ policy })])
  api.getTeamRepos.mockResolvedValue({ all: false, only: ["gitlab.com/acme"] })
  api.getTeamProfilePolicy.mockResolvedValue({ personalSkills: false, commands: false, personalPlaybooks: false })
  api.createTeam.mockResolvedValue(web({ id: "team-2", name: "Web (cópia)" }))
  renderWithQuery(<TeamsSection {...links} />, admin)
  await openTeam()
  await userEvent.click(screen.getByRole("button", { name: "Duplicar o time Web" }))
  expect(screen.getByLabelText("Nome do time", { selector: "#team-name" })).toHaveFocus()
  await userEvent.click(screen.getByRole("button", { name: "Criar time" }))
  await waitFor(() => expect(api.setTeamProfilePolicy).toHaveBeenCalled())
  expect(api.createTeam).toHaveBeenCalledWith("Web (cópia)")
  expect(api.updateTeam).toHaveBeenCalledWith("team-2", { name: "Web (cópia)", policy })
  expect(api.setTeamRepos).toHaveBeenCalledWith("team-2", {
    all: false,
    only: ["gitlab.com/acme"],
    previous: ALL_REPOS,
  })
  expect(api.setTeamProfilePolicy).toHaveBeenCalledWith("team-2", {
    personalSkills: false,
    commands: false,
    personalPlaybooks: false,
  })
  expect(api.addTeamMember).not.toHaveBeenCalled()
  await waitFor(() => expect(screen.getByRole("button", { name: "Duplicar o time Web" })).toHaveFocus())
})

it("diz quando a cópia do time parou no meio, e não cria nada se não leu as regras", async () => {
  api.getTeamProfilePolicy.mockRejectedValueOnce(new Error("fora do ar"))
  api.createTeam.mockResolvedValue(web({ id: "team-2", name: "Web (cópia)" }))
  api.updateTeam.mockRejectedValue(new Error("caiu"))
  renderWithQuery(<TeamsSection {...links} />, admin)
  await openTeam()
  await userEvent.click(screen.getByRole("button", { name: "Duplicar o time Web" }))
  await userEvent.click(screen.getByRole("button", { name: "Criar time" }))
  await waitFor(() => expect(toast.error).toHaveBeenCalledTimes(1))
  expect(api.createTeam).not.toHaveBeenCalled()
  api.getTeamProfilePolicy.mockResolvedValue({ personalSkills: true, commands: true, personalPlaybooks: true })
  await userEvent.click(screen.getByRole("button", { name: "Criar time" }))
  await waitFor(() =>
    expect(toast.error).toHaveBeenLastCalledWith("Não foi possível duplicar o time", {
      description: expect.stringMatching(/foi criado, mas sem todas as regras.*caiu/),
    })
  )
})

it("quem não cria times não vê a ação", async () => {
  renderWithQuery(<TeamsSection {...links} />)
  await openTeam()
  expect(await screen.findByRole("button", { name: "Apagar o time Web" })).toBeInTheDocument()
  expect(screen.queryByRole("button", { name: /Duplicar/ })).toBeNull()
})

it("a organização liga as contas de time, e só então oferece todos os repositórios", async () => {
  const ANY = "Uma conta de time pode alcançar todos os repositórios"
  const policy = { maintainersEdit: true }
  api.setOrganization.mockImplementation(async (o) => {
    api.getOrganization.mockResolvedValue(o)
    return o
  })
  renderWithQuery(<TeamsSection {...links} />, admin)
  const allow = await screen.findByRole("switch", { name: "Os times podem ter contas de código" })
  expect(allow).not.toBeChecked()
  expect(screen.queryByRole("switch", { name: ANY })).toBeNull()
  await userEvent.click(allow)
  await waitFor(() =>
    expect(api.setOrganization).toHaveBeenCalledWith({ name: "Acme", policy: { ...policy, teamAccounts: true } })
  )
  await userEvent.click(await screen.findByRole("switch", { name: ANY }))
  await waitFor(() =>
    expect(api.setOrganization).toHaveBeenLastCalledWith({
      name: "Acme",
      policy: { ...policy, teamAccounts: true, teamAccountsAnyRepo: true },
    })
  )
})

it("o time recusa as contas próprias que a organização permite", async () => {
  api.getOrganization.mockResolvedValue({ name: "Acme", policy: { maintainersEdit: true, teamAccounts: true } })
  api.updateTeam.mockResolvedValue(web())
  renderWithQuery(<TeamsSection {...links} />, admin)
  await openTeam()
  const uses = await screen.findByRole("switch", { name: "O time usa contas de código próprias" })
  expect(uses).toBeChecked()
  await userEvent.click(uses)
  await waitFor(() =>
    expect(api.updateTeam).toHaveBeenCalledWith(
      "team-web",
      expect.objectContaining({ policy: { maintainersEdit: true, noTeamAccounts: true } })
    )
  )
})

it("a organização deixa de aceitar tokens pessoais novos", async () => {
  api.setOrganization.mockResolvedValue(undefined)
  renderWithQuery(<TeamsSection {...links} />, admin)
  await userEvent.click(
    await screen.findByRole("switch", { name: "As pessoas podem conectar contas de código com token pessoal" })
  )
  await waitFor(() =>
    expect(api.setOrganization).toHaveBeenCalledWith({
      name: "Acme",
      policy: { maintainersEdit: true, personalTokensOff: true },
    })
  )
})

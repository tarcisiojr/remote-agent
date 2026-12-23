import { screen, waitFor, within } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { beforeEach, expect, it, vi } from "vitest"

import type { Schedule } from "@/lib/api"
import { account, OWNER_CAN, PERSONAL_ACCOUNT, TEAM_WEB, renderWithQuery } from "@/test/render"
import { rowAction } from "@/test/row-menu"
import { SchedulesBlock } from "./schedules-block"

const { api, toast } = vi.hoisted(() => ({
  api: {
    listSchedules: vi.fn(),
    saveSchedule: vi.fn(),
    runSchedule: vi.fn(),
    deleteSchedule: vi.fn(),
    listBlueprints: vi.fn(),
    listAgents: vi.fn(),
    matchConnection: vi.fn(),
    listTeamAccounts: vi.fn(),
    getOrganization: vi.fn(),
    listTeams: vi.fn(),
    getPolicy: vi.fn(),
    listSecrets: vi.fn(),
    listVariables: vi.fn(),
    listTeamVariables: vi.fn(),
  },
  toast: { success: vi.fn(), error: vi.fn() },
}))
vi.mock("@/lib/api", () => ({ api }))
vi.mock("sonner", () => ({ toast }))

const deps: Schedule = {
  id: "sch-1",
  name: "Dependências",
  repoUrl: "https://github.com/dono/api",
  blueprint: "auto",
  agent: "",
  permissionMode: "bypassPermissions",
  instructions: "Atualize as dependências",
  cron: "0 9 * * 1",
  timeZone: "America/Sao_Paulo",
  paused: false,
  ownerId: "ana",
  can: OWNER_CAN.trigger,
  nextRunAt: new Date(Date.now() + 3600_000).toISOString(),
  blocked: "",
  lastEvent: "concluída",
  lastEventAt: new Date(Date.now() - 60_000).toISOString(),
}

beforeEach(() => {
  vi.clearAllMocks()
  api.listSchedules.mockResolvedValue([
    deps,
    { ...deps, id: "sch-2", name: "Parada", repoUrl: "", paused: true, nextRunAt: null, lastEventAt: null },
  ])
  api.listBlueprints.mockResolvedValue([
    { id: "bp-api", name: "API", description: "", sessionInit: "", memoryMb: 0, source: "snapshot" },
  ])
  api.listAgents.mockResolvedValue([
    { id: "claude", name: "Claude Code", prompt: "argument", enabled: true, default: true, custom: false },
    { id: "opencode", name: "OpenCode", prompt: "option", enabled: true, default: false, custom: false },
  ])
  api.saveSchedule.mockResolvedValue(deps)
  api.matchConnection.mockResolvedValue({ connectionId: "", reason: "not_connected", candidates: [] })
  api.listTeamAccounts.mockResolvedValue({ rules: { enabled: true, anyRepo: false }, items: [] })
  api.getOrganization.mockResolvedValue({ name: "Acme", policy: { maintainersEdit: false } })
  api.listTeams.mockResolvedValue([])
  api.getPolicy.mockResolvedValue({ sandbox: { taskVariables: { value: true, origin: "installation" } } })
  api.listSecrets.mockResolvedValue(["NPM_TOKEN"])
  api.listVariables.mockResolvedValue({ items: [], limit: 50 })
  api.runSchedule.mockResolvedValue(undefined)
  api.deleteSchedule.mockResolvedValue(undefined)
})

async function choose(label: string, option: string) {
  await userEvent.click(screen.getByRole("combobox", { name: label }))
  await userEvent.click(await screen.findByRole("option", { name: option }))
}

it("lista as tarefas, executa, pausa e remove", async () => {
  renderWithQuery(<SchedulesBlock />)
  expect(await screen.findByText("github.com/dono/api")).toBeTruthy()
  expect(screen.getByText(/pausada/)).toBeTruthy()
  expect(screen.getByText(/Última .*: concluída/)).toBeTruthy()
  await userEvent.click(screen.getByRole("button", { name: "Executar Dependências agora" }))
  await waitFor(() => expect(toast.success).toHaveBeenCalledWith("Execução iniciada", expect.anything()))
  await userEvent.click(screen.getByRole("switch", { name: "Tarefa Dependências ativa" }))
  await waitFor(() => expect(api.saveSchedule).toHaveBeenCalledWith("sch-1", expect.objectContaining({ paused: true })))
  await rowAction("Parada", "Remover")
  await userEvent.click(within(await screen.findByRole("alertdialog")).getByRole("button", { name: "Remover" }))
  await waitFor(() => expect(api.deleteSchedule).toHaveBeenCalledWith("sch-2"))
})

it("agenda uma tarefa semanal e uma com cron", async () => {
  api.listSchedules.mockResolvedValue([])
  renderWithQuery(<SchedulesBlock />)
  expect(await screen.findByText(/Nenhuma tarefa agendada/)).toBeTruthy()
  await userEvent.click(screen.getByRole("button", { name: "Agendar tarefa" }))
  const form = screen.getByRole("form", { name: "Agendar tarefa" })
  await userEvent.type(within(form).getByLabelText("Nome"), "Revisar issues")
  await userEvent.type(within(form).getByLabelText("O que o agente deve fazer"), "Feche as paradas")
  await userEvent.type(within(form).getByLabelText("Repositório (opcional)"), "x")
  expect(within(form).getByText(/URL/)).toBeTruthy()
  await userEvent.clear(within(form).getByLabelText("Repositório (opcional)"))
  await choose("Quando", "Toda semana")
  await choose("Dia", "Sexta-feira")
  await choose("Blueprint", "API")
  await choose("Permissões do agente", "Aceita edições, pede para comandos")
  await userEvent.click(within(form).getByRole("button", { name: "Agendar" }))
  await waitFor(() =>
    expect(api.saveSchedule).toHaveBeenCalledWith(
      null,
      expect.objectContaining({
        name: "Revisar issues",
        cron: "0 9 * * 5",
        blueprint: "bp-api",
        permissionMode: "acceptEdits",
      })
    )
  )
  expect(toast.success).toHaveBeenCalledWith("Tarefa agendada")

  await userEvent.click(await screen.findByRole("button", { name: "Agendar tarefa" }))
  await choose("Quando", "Personalizada (cron)")
  const cron = screen.getByLabelText("Expressão cron")
  await userEvent.clear(cron)
  await userEvent.type(cron, "30 2 1 * *")
  await userEvent.type(screen.getByLabelText("Nome"), "Mensal")
  await userEvent.type(screen.getByLabelText("O que o agente deve fazer"), "Relatório")
  await userEvent.click(screen.getByRole("button", { name: "Agendar" }))
  await waitFor(() =>
    expect(api.saveSchedule).toHaveBeenLastCalledWith(null, expect.objectContaining({ cron: "30 2 1 * *" }))
  )
})

it("edita, cancela e avisa os erros", async () => {
  api.saveSchedule.mockRejectedValue(new Error("cron curto demais"))
  api.runSchedule.mockRejectedValue(new Error("em andamento"))
  renderWithQuery(<SchedulesBlock />)
  await userEvent.click(await screen.findByRole("button", { name: "Editar Dependências" }))
  const form = screen.getByRole("form", { name: "Editar Dependências" })
  expect(within(form).getByText(/começa outra sandbox/)).toBeTruthy()
  const time = within(form).getByLabelText("Horário")
  await userEvent.clear(time)
  await userEvent.type(time, "10:30")
  await userEvent.click(within(form).getByRole("button", { name: "Salvar" }))
  await waitFor(() => expect(toast.error).toHaveBeenCalled())
  await userEvent.click(within(form).getByRole("button", { name: "Cancelar" }))
  expect(screen.queryByRole("form")).toBeNull()
  await userEvent.click(screen.getByRole("button", { name: "Executar Dependências agora" }))
  await waitFor(() => expect(toast.error).toHaveBeenCalledTimes(2))
})

it("avisa quando não consegue ler as tarefas", async () => {
  api.listSchedules.mockRejectedValue(new Error("fora do ar"))
  renderWithQuery(<SchedulesBlock />)
  expect(await screen.findByText("Não foi possível carregar as tarefas agendadas: fora do ar")).toBeTruthy()
})

it("agenda com outro agente e mostra qual na lista", async () => {
  api.listSchedules.mockResolvedValue([{ ...deps, agent: "opencode" }])
  renderWithQuery(<SchedulesBlock />)
  expect(await screen.findByText(/· OpenCode$/)).toBeTruthy()
  await userEvent.click(screen.getByRole("button", { name: "Editar Dependências" }))
  const form = screen.getByRole("form", { name: "Editar Dependências" })
  expect(within(form).getByText(/cada uma começa uma conversa nova/)).toBeTruthy()
  expect(within(form).queryByLabelText("Permissões do agente")).toBeNull()
  await choose("Agente", "O do ambiente")
  expect(within(form).getByText(/continuam a mesma conversa/)).toBeTruthy()
  expect(within(form).getByLabelText("Permissões do agente")).toBeTruthy()
  await userEvent.click(within(form).getByRole("button", { name: "Salvar" }))
  await waitFor(() => expect(api.saveSchedule).toHaveBeenCalledWith("sch-1", expect.objectContaining({ agent: "" })))
})

it("agenda para o time, e a de um colega só mostra", async () => {
  api.listSchedules.mockResolvedValue([
    { ...deps, ownerId: "bia", ownerName: "Bia", teamId: "team-web", can: ["trigger:view"] },
  ])
  renderWithQuery(<SchedulesBlock />, { teams: [TEAM_WEB] })
  expect(await screen.findByText("de Bia · time Web")).toBeTruthy()
  expect(screen.getByRole("switch", { name: "Tarefa Dependências ativa" })).toHaveAttribute("aria-disabled", "true")
  for (const name of [/Executar/, /Editar/, /Remover/]) {
    expect(screen.queryByRole("button", { name })).toBeNull()
  }
  await userEvent.click(screen.getByRole("button", { name: "Agendar tarefa" }))
  await userEvent.type(screen.getByLabelText("Nome"), "Revisar")
  await userEvent.type(screen.getByLabelText("O que o agente deve fazer"), "Revise")
  await choose("Quem vê", "Time Web")
  await userEvent.click(screen.getByRole("button", { name: "Agendar" }))
  await waitFor(() =>
    expect(api.saveSchedule).toHaveBeenCalledWith(null, expect.objectContaining({ teamId: "team-web" }))
  )
})

it("o maintainer altera a tarefa de um colega sem trocar o time", async () => {
  api.listSchedules.mockResolvedValue([
    { ...deps, ownerId: "bia", ownerName: "Bia", teamId: "team-web", can: ["trigger:edit", "trigger:view"] },
  ])
  renderWithQuery(<SchedulesBlock />, { teams: [TEAM_WEB] })
  await userEvent.click(await screen.findByRole("button", { name: "Editar Dependências" }))
  expect(screen.queryByRole("combobox", { name: "Quem vê" })).toBeNull()
  await userEvent.click(screen.getByRole("button", { name: "Salvar" }))
  await waitFor(() =>
    expect(api.saveSchedule).toHaveBeenCalledWith("sch-1", expect.objectContaining({ teamId: "team-web" }))
  )
})

it("o maintainer não troca o que roda com a conta da dona", async () => {
  const can = OWNER_CAN.trigger.filter((a) => a !== "trigger:lend")
  api.listSchedules.mockResolvedValue([{ ...deps, ownerId: "bia", ownerName: "Bia", teamId: "team-web", can }])
  renderWithQuery(<SchedulesBlock />, { teams: [TEAM_WEB] })
  await userEvent.click(await screen.findByRole("button", { name: "Editar Dependências" }))
  expect(screen.getByText(/só Bia troca/)).toBeTruthy()
  for (const label of ["Repositório (opcional)", "Blueprint", "Permissões do agente", "Quem vê"]) {
    expect(screen.queryByLabelText(label), label).toBeNull()
  }
  await userEvent.type(screen.getByLabelText("O que o agente deve fazer"), " do front")
  await userEvent.click(screen.getByRole("button", { name: "Salvar" }))
  await waitFor(() =>
    expect(api.saveSchedule).toHaveBeenCalledWith(
      "sch-1",
      expect.objectContaining({
        instructions: "Atualize as dependências do front",
        repoUrl: deps.repoUrl,
        blueprint: deps.blueprint,
        permissionMode: deps.permissionMode,
        teamId: "team-web",
      })
    )
  )
})

const onGitHub = { baseUrl: "https://github.com", provider: "github" as const }
const two = [account({ ...onGitHub, default: false }), { ...PERSONAL_ACCOUNT, ...onGitHub }]

it("mantém a conta da tarefa e só envia a que a pessoa trocar", async () => {
  api.listSchedules.mockResolvedValue([{ ...deps, connectionId: "con-pessoal" }])
  api.matchConnection.mockResolvedValue({ connectionId: "", reason: "connection_ambiguous", candidates: two })
  renderWithQuery(<SchedulesBlock />)
  await userEvent.click(await screen.findByRole("button", { name: "Editar Dependências" }))
  expect(await screen.findByLabelText("Conta de código")).toHaveTextContent("Pessoal")
  await userEvent.click(screen.getByRole("button", { name: "Salvar" }))
  await waitFor(() => expect(api.saveSchedule).toHaveBeenCalledTimes(1))
  expect(api.saveSchedule.mock.lastCall?.[1].connectionId).toBeUndefined()

  await userEvent.click(await screen.findByRole("button", { name: "Editar Dependências" }))
  await screen.findByLabelText("Conta de código")
  await choose("Conta de código", "Trabalho")
  await userEvent.click(screen.getByRole("button", { name: "Salvar" }))
  await waitFor(() =>
    expect(api.saveSchedule).toHaveBeenLastCalledWith(
      "sch-1",
      expect.objectContaining({ connectionId: "con-trabalho" })
    )
  )
})

it("a tarefa parada diz por quê e ainda dá para editar, mas não mudar para outro repositório fora da lista", async () => {
  const blocked = "a organização não deixa os agentes trabalharem em github.com/dono/api"
  api.listSchedules.mockResolvedValue([{ ...deps, blocked }])
  api.matchConnection.mockResolvedValue({ connectionId: "", reason: "", blocked, candidates: [] })
  renderWithQuery(<SchedulesBlock />)
  expect(await screen.findByText(`Parado: ${blocked}.`)).toBeInTheDocument()
  await userEvent.click(screen.getByRole("button", { name: "Editar Dependências" }))
  expect(await screen.findByText(`${blocked}.`)).toBeInTheDocument()
  expect(screen.getByRole("button", { name: "Salvar" })).toBeEnabled()
  await userEvent.type(screen.getByLabelText("Repositório (opcional)"), "-2")
  await waitFor(() => expect(screen.getByRole("button", { name: "Salvar" })).toBeDisabled())
})

it("o maintainer edita sem ver as contas nem depender das dele", async () => {
  const can = OWNER_CAN.trigger.filter((a) => a !== "trigger:lend")
  api.listSchedules.mockResolvedValue([{ ...deps, ownerId: "bia", ownerName: "Bia", teamId: "team-web", can }])
  api.matchConnection.mockResolvedValue({ connectionId: "", reason: "connection_ambiguous", candidates: two })
  renderWithQuery(<SchedulesBlock />, { teams: [TEAM_WEB] })
  await userEvent.click(await screen.findByRole("button", { name: "Editar Dependências" }))
  await userEvent.click(screen.getByRole("button", { name: "Salvar" }))
  await waitFor(() => expect(api.saveSchedule).toHaveBeenCalled())
  expect(api.matchConnection).not.toHaveBeenCalled()
})

it("duplica uma tarefa, que nasce pausada", async () => {
  api.listSchedules.mockResolvedValue([{ ...deps, connectionId: "con-pessoal" }])
  api.matchConnection.mockResolvedValue({
    connectionId: "con-pessoal",
    reason: "",
    candidates: [account({ baseUrl: "https://github.com" }), PERSONAL_ACCOUNT],
  })
  renderWithQuery(<SchedulesBlock />)
  await rowAction("Dependências", "Duplicar")
  const form = within(screen.getByRole("form", { name: "Duplicar Dependências" }))
  expect(form.getByLabelText("Nome")).toHaveFocus()
  expect(screen.getByText(/nasce pausada/)).toBeInTheDocument()
  await userEvent.click(form.getByRole("button", { name: "Cancelar" }))
  expect(await screen.findByRole("button", { name: "Mais ações de Dependências" })).toHaveFocus()

  await rowAction("Dependências", "Duplicar")
  await waitFor(() => expect(screen.getByRole("button", { name: "Criar pausada" })).toBeEnabled())
  await waitFor(() => expect(screen.getByLabelText("Conta de código")).toBeInTheDocument())
  await userEvent.click(screen.getByRole("button", { name: "Criar pausada" }))
  await waitFor(() =>
    expect(api.saveSchedule).toHaveBeenCalledWith(
      null,
      expect.objectContaining({
        name: "Dependências (cópia)",
        paused: true,
        cron: deps.cron,
        connectionId: "con-pessoal",
      })
    )
  )
})

it("editar outra tarefa troca o formulário da cópia", async () => {
  renderWithQuery(<SchedulesBlock />)
  await rowAction("Dependências", "Duplicar")
  await userEvent.click(screen.getByRole("button", { name: "Editar Parada" }))
  expect(screen.queryByRole("form", { name: "Duplicar Dependências" })).toBeNull()
  expect(screen.getByRole("form", { name: "Editar Parada" })).toBeInTheDocument()
})

const robot = { ...account({ id: "con-robo", name: "Robô da Web", username: "acme-bot" }), teamId: TEAM_WEB.id }
const ofTeam: Schedule = { ...deps, teamId: TEAM_WEB.id, teamAccount: "acme-bot", connectionId: robot.id }

it("mostra a conta do time na lista e no formulário", async () => {
  api.listSchedules.mockResolvedValue([ofTeam])
  api.matchConnection.mockResolvedValue({ connectionId: robot.id, reason: "", blocked: "", candidates: [robot] })
  renderWithQuery(<SchedulesBlock />, { teams: [TEAM_WEB] })
  expect(await screen.findByText(/Age como/)).toHaveTextContent("Age como @acme-bot, conta do time")
  await userEvent.click(screen.getByRole("button", { name: "Editar Dependências" }))
  expect(
    await screen.findByText("O agente trabalha como @acme-bot. O MR ou PR diz que você autorizou.")
  ).toBeInTheDocument()
  expect(api.matchConnection).toHaveBeenLastCalledWith(deps.repoUrl, {
    teamId: TEAM_WEB.id,
    connectionId: robot.id,
    unattended: true,
    existing: true,
  })
})

it("tirar do time a tarefa que usa a conta dele pede outra conta", async () => {
  api.listSchedules.mockResolvedValue([ofTeam])
  api.matchConnection.mockImplementation(async (_url: string, { teamId }: { teamId: string }) => ({
    connectionId: teamId ? robot.id : "con-trabalho",
    reason: "",
    blocked: "",
    candidates: teamId ? [account(), robot] : [account()],
  }))
  renderWithQuery(<SchedulesBlock />, { teams: [TEAM_WEB] })
  await userEvent.click(await screen.findByRole("button", { name: "Editar Dependências" }))
  await screen.findByText(/O agente trabalha como @acme-bot/)
  await choose("Quem vê", "Só eu")
  expect(await screen.findByText(/A conta que era usada não está mais disponível/)).toBeInTheDocument()
  const save = screen.getByRole("button", { name: "Salvar" })
  expect(save).toBeDisabled()
  await choose("Conta de código", "Trabalho")
  await userEvent.click(save)
  await waitFor(() =>
    expect(api.saveSchedule).toHaveBeenCalledWith(
      "sch-1",
      expect.objectContaining({ teamId: "", connectionId: "con-trabalho" })
    )
  )
})

it("quem volta ao time religa a tarefa com o robô de antes, que já vem escolhido", async () => {
  api.listSchedules.mockResolvedValue([{ ...ofTeam, teamId: "", teamAccount: "" }])
  api.matchConnection.mockImplementation(async (_url: string, { teamId }: { teamId: string }) => ({
    connectionId: robot.id,
    reason: "",
    blocked: "",
    candidates: teamId ? [account(), robot] : [account()],
  }))
  renderWithQuery(<SchedulesBlock />, { teams: [TEAM_WEB] })
  await userEvent.click(await screen.findByRole("button", { name: "Editar Dependências" }))
  expect(await screen.findByText(/A conta que era usada não está mais disponível/)).toBeInTheDocument()
  await choose("Quem vê", "Time Web")
  await screen.findByText(/O agente trabalha como @acme-bot/)
  await userEvent.click(screen.getByRole("button", { name: "Salvar" }))
  await waitFor(() =>
    expect(api.saveSchedule).toHaveBeenCalledWith(
      "sch-1",
      expect.objectContaining({ teamId: TEAM_WEB.id, connectionId: robot.id })
    )
  )
})

it("a que recebe todas pede revisão, e só a escolha mudada é enviada", async () => {
  api.listSchedules.mockResolvedValue([{ ...deps, variablesMode: "all", variables: { mode: "all", unreviewed: true } }])
  renderWithQuery(<SchedulesBlock />)
  await userEvent.click(await screen.findByRole("button", { name: /revisar as variáveis de Dependências/ }))
  await userEvent.click(screen.getByRole("button", { name: "Salvar" }))
  await waitFor(() => expect(api.saveSchedule).toHaveBeenCalled())
  expect(api.saveSchedule.mock.calls[0][1].variables).toBeUndefined()

  await userEvent.click(await screen.findByRole("button", { name: /revisar as variáveis de Dependências/ }))
  expect(screen.getByText(/vale também na sandbox deste agendamento já aberta/)).toBeTruthy()
  await choose("Suas variáveis", "Só as que eu escolher")
  expect(screen.getByRole("button", { name: "Salvar" })).toBeDisabled()
  await userEvent.click(await screen.findByRole("checkbox", { name: "NPM_TOKEN" }))
  await userEvent.click(screen.getByRole("button", { name: "Salvar" }))
  await waitFor(() => expect(api.saveSchedule).toHaveBeenCalledTimes(2))
  expect(api.saveSchedule.mock.calls[1][1].variables).toEqual({ mode: "named", names: ["NPM_TOKEN"] })
})

it("quem não é dono vê só o modo", async () => {
  const can = deps.can.filter((c) => c !== "trigger:variables")
  api.listSchedules.mockResolvedValue([{ ...deps, can, variablesMode: "named" }])
  renderWithQuery(<SchedulesBlock />)
  expect(await screen.findByText("Recebe algumas variáveis do dono")).toBeTruthy()
  await userEvent.click(screen.getByRole("button", { name: "Editar Dependências" }))
  expect(screen.queryByRole("combobox", { name: "Suas variáveis" })).toBeNull()
})

import { screen, waitFor, within } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { beforeEach, expect, it, vi } from "vitest"

import { account, OWNER_CAN, PERSONAL_ACCOUNT, TEAM_WEB, renderWithQuery } from "@/test/render"
import { rowAction } from "@/test/row-menu"
import type { Me } from "@/lib/api"
import { Triggers } from "./trigger-list"

const { api, toast } = vi.hoisted(() => ({
  api: {
    listTriggers: vi.fn(),
    listBlueprints: vi.fn(),
    listConnections: vi.fn(),
    listTeamAccounts: vi.fn(),
    matchConnection: vi.fn(),
    updateTrigger: vi.fn(),
    createTrigger: vi.fn(),
    deleteTrigger: vi.fn(),
    listAgents: vi.fn(),
    getPolicy: vi.fn(),
    listSecrets: vi.fn(),
    listVariables: vi.fn(),
    listTeamVariables: vi.fn(),
  },
  toast: { success: vi.fn(), error: vi.fn() },
}))
vi.mock("@/lib/api", () => ({ api }))
vi.mock("sonner", () => ({ toast }))

const trigger = {
  id: "trg-1",
  provider: "gitlab",
  name: "",
  ownerId: "ana",
  can: OWNER_CAN.trigger,
  repoUrl: "https://gitlab.com/g/p",
  label: "agent",
  blueprint: "auto",
  permissionMode: "bypassPermissions",
  allowedUsers: [],
  instructions: "",
  listen: "task",
  mention: "",
  lastEvent: "",
  lastEventAt: null,
  webhookUrl: "https://agentes.empresa/api/hooks/gitlab/trg-1",
  createdAt: "2026-12-20T12:00:00Z",
}

const agents = [
  { id: "claude", name: "Claude Code", prompt: "argument", enabled: true, default: true, custom: false },
  { id: "opencode", name: "OpenCode", prompt: "option", enabled: true, default: false, custom: false },
  { id: "mudo", name: "Mudo", prompt: "none", enabled: true, default: false, custom: true },
  {
    id: "mudo-login",
    name: "Mudo: entrar",
    prompt: "none",
    enabled: true,
    default: false,
    custom: true,
    loginOf: "mudo",
  },
  { id: "acme", name: "Acme", prompt: "none", base: "claude", enabled: true, default: false, custom: true },
  { id: "fora", name: "Fora", prompt: "argument", enabled: false, default: false, custom: true },
]

beforeEach(() => {
  vi.clearAllMocks()
  api.listTriggers.mockResolvedValue([])
  api.listBlueprints.mockResolvedValue([])
  api.listAgents.mockResolvedValue(agents)
  api.listConnections.mockResolvedValue([account()])
  api.listTeamAccounts.mockResolvedValue({ rules: { enabled: true, anyRepo: false }, items: [] })
  api.matchConnection.mockImplementation(async (url: string) =>
    url.startsWith("https://gitlab.com")
      ? { connectionId: "con-trabalho", reason: "", candidates: [account()] }
      : { connectionId: "", reason: "not_connected", candidates: [] }
  )
  api.getPolicy.mockResolvedValue({ sandbox: { taskVariables: { value: true, origin: "installation" } } })
})

async function openForm(me: Partial<Me> = {}) {
  const user = userEvent.setup()
  renderWithQuery(<Triggers />, me)
  await user.click(screen.getByRole("button", { name: "Novo gatilho" }))
  return { user, form: within(screen.getByRole("form", { name: "Novo gatilho" })) }
}

it("cria o gatilho e mostra onde configurar o webhook", async () => {
  api.createTrigger.mockResolvedValue({ ...trigger, secret: "segredo-do-webhook" })
  const { user, form } = await openForm()
  const submit = form.getByRole("button", { name: "Criar gatilho" })
  expect(submit).toBeDisabled()
  await user.type(form.getByLabelText("Repositório"), "https://gitlab.com/g/p")
  await user.type(form.getByLabelText("Quem mais pode acionar"), "@bia, caio")
  await user.click(submit)

  expect(await screen.findByText("Configure o webhook no GitLab")).toBeInTheDocument()
  expect(screen.getByText("segredo-do-webhook")).toBeInTheDocument()
  expect(api.createTrigger).toHaveBeenCalledWith({
    label: "agent",
    allowedUsers: ["bia", "caio"],
    listen: "task",
    mention: "/agent",
    repoUrl: "https://gitlab.com/g/p",
    blueprint: "auto",
    agent: "",
    permissionMode: "bypassPermissions",
    instructions: "",
    variables: { mode: "none" },
  })
})

it("escolhe o agente que executa as tarefas", async () => {
  api.createTrigger.mockResolvedValue({ ...trigger, agent: "opencode", secret: "s" })
  const { user, form } = await openForm()
  await user.type(form.getByLabelText("Repositório"), "https://gitlab.com/g/p")
  expect(form.getByText("O do blueprint; sem ele, Claude Code.")).toBeInTheDocument()
  await user.click(form.getByRole("combobox", { name: "Agente" }))
  const options = (await screen.findAllByRole("option")).map((o) => o.textContent)
  expect(options).toEqual(["O do ambiente", "Claude Code", "OpenCode", "Acme"])
  await user.click(screen.getByRole("option", { name: "OpenCode" }))
  expect(form.getByText(/Não retoma a conversa/)).toBeInTheDocument()
  expect(form.queryByLabelText("Permissões do agente")).toBeNull()
  await user.click(form.getByRole("button", { name: "Criar gatilho" }))
  await waitFor(() => expect(api.createTrigger).toHaveBeenCalledWith(expect.objectContaining({ agent: "opencode" })))
})

it("mostra o agente de cada gatilho", async () => {
  api.listTriggers.mockResolvedValue([
    trigger,
    { ...trigger, id: "trg-2", agent: "opencode" },
    { ...trigger, id: "trg-3", agent: "sumiu" },
  ])
  renderWithQuery(<Triggers />)
  expect(await screen.findAllByRole("button", { name: /^O do ambiente · Autônomo: trocar o agente/ })).toHaveLength(2)
  expect(await screen.findAllByRole("button", { name: /^OpenCode: trocar o agente/ })).toHaveLength(2)
  expect(screen.getAllByRole("button", { name: /^sumiu: trocar o agente/ })).toHaveLength(2)
})

it("avisa quando falta conectar a conta do repositório", async () => {
  const { user, form } = await openForm()
  await user.type(form.getByLabelText("Repositório"), "https://github.com/g/p")
  expect(await form.findByText(/Nenhuma conta de código conectada neste servidor/)).toBeInTheDocument()
})

it("mantém o formulário quando a plataforma recusa", async () => {
  api.createTrigger.mockRejectedValue(new Error("label inválida"))
  const { user, form } = await openForm()
  await user.type(form.getByLabelText("Repositório"), "https://gitlab.com/g/p")
  await user.click(form.getByRole("button", { name: "Criar gatilho" }))
  await waitFor(() =>
    expect(toast.error).toHaveBeenCalledWith("Não foi possível criar o gatilho", { description: "label inválida" })
  )
  expect(screen.getByRole("form", { name: "Novo gatilho" })).toBeInTheDocument()
})

it("só remove depois de confirmar", async () => {
  api.listTriggers.mockResolvedValue([trigger])
  api.deleteTrigger.mockResolvedValue(undefined)
  const user = userEvent.setup()
  renderWithQuery(<Triggers />)
  await rowAction("gatilho de gitlab.com/g/p", "Remover")
  expect(api.deleteTrigger).not.toHaveBeenCalled()
  await user.click(await screen.findByRole("button", { name: "Remover" }))
  await waitFor(() => expect(api.deleteTrigger).toHaveBeenCalledWith("trg-1"))
})

it("mostra o gatilho de um colega sem deixar mudar nada", async () => {
  api.listTriggers.mockResolvedValue([
    {
      ...trigger,
      ownerId: "bia",
      ownerName: "Bia",
      teamId: "team-web",
      instructions: "Responda no MR",
      can: ["trigger:view"],
    },
  ])
  renderWithQuery(<Triggers />, { teams: [TEAM_WEB] })
  expect(await screen.findByText("de Bia · time Web")).toBeTruthy()
  expect(screen.getByText("Responda no MR")).toBeTruthy()
  expect(screen.getByText("Só o dono", { selector: "td:nth-child(5) *" })).toBeTruthy()
  // Duplicar cria um gatilho de quem duplica; no do colega, nada muda.
  expect(screen.getAllByRole("button").map((b) => b.getAttribute("aria-label") ?? b.textContent)).toEqual([
    "Novo gatilho",
    "Duplicar gatilho de gitlab.com/g/p",
  ])
})

it("mostra por que um gatilho está parado", async () => {
  api.listTriggers.mockResolvedValue([
    { ...trigger, blocked: "o time não deixa os agentes trabalharem em gitlab.com/g/p" },
    { ...trigger, id: "trg-2", blocked: "" },
  ])
  renderWithQuery(<Triggers />)
  expect(await screen.findByText("Parado: o time não deixa os agentes trabalharem em gitlab.com/g/p.")).toBeVisible()
  expect(screen.getAllByText(/^Parado/)).toHaveLength(1)
})

it("não cria gatilho em repositório que o time não libera", async () => {
  api.matchConnection.mockImplementation(async (_url: string, { teamId }: { teamId: string }) => ({
    connectionId: "con-trabalho",
    reason: "",
    blocked: teamId ? "o time não deixa os agentes trabalharem em gitlab.com/g/p" : "",
    candidates: [account()],
  }))
  const { user, form } = await openForm({ teams: [TEAM_WEB] })
  await user.type(form.getByLabelText("Repositório"), "https://gitlab.com/g/p")
  await waitFor(() => expect(form.getByRole("button", { name: "Criar gatilho" })).toBeEnabled())
  await user.click(form.getByLabelText("Quem vê"))
  await user.click(await screen.findByRole("option", { name: "Time Web" }))
  expect(await form.findByText(/o time não deixa/)).toBeInTheDocument()
  expect(form.getByRole("button", { name: "Criar gatilho" })).toBeDisabled()
})

it("com uma conta só, não fala em conta de código", async () => {
  api.listTriggers.mockResolvedValue([{ ...trigger, connectionId: "con-trabalho" }])
  const { user, form } = await openForm()
  await user.type(form.getByLabelText("Repositório"), "https://gitlab.com/g/p")
  await waitFor(() => expect(api.matchConnection).toHaveBeenCalledWith("https://gitlab.com/g/p", expect.anything()))
  expect(form.queryByLabelText("Conta de código")).toBeNull()
  expect(screen.queryByRole("button", { name: /conta de código/ })).toBeNull()
})

it("espera a escolha quando mais de uma conta serve ao repositório novo", async () => {
  api.matchConnection.mockResolvedValue({
    connectionId: "",
    reason: "connection_ambiguous",
    candidates: [account({ default: false }), PERSONAL_ACCOUNT],
  })
  api.createTrigger.mockResolvedValue({ ...trigger, secret: "s" })
  const { user, form } = await openForm()
  await user.type(form.getByLabelText("Repositório"), "https://gitlab.com/g/p")
  expect(await form.findByText(/Mais de uma conta serve/)).toBeInTheDocument()
  expect(form.getByRole("button", { name: "Criar gatilho" })).toBeDisabled()
  await user.click(form.getByLabelText("Conta de código"))
  await user.click(await screen.findByRole("option", { name: "Pessoal" }))
  await user.click(form.getByRole("button", { name: "Criar gatilho" }))
  await waitFor(() =>
    expect(api.createTrigger).toHaveBeenCalledWith(expect.objectContaining({ connectionId: "con-pessoal" }))
  )
})

it("troca a conta de um gatilho, só para o dono", async () => {
  api.listConnections.mockResolvedValue([account(), PERSONAL_ACCOUNT])
  api.matchConnection.mockResolvedValue({
    connectionId: "con-trabalho",
    reason: "",
    candidates: [account(), PERSONAL_ACCOUNT],
  })
  api.updateTrigger.mockResolvedValue(trigger)
  api.listTriggers.mockResolvedValue([
    { ...trigger, connectionId: "con-trabalho" },
    { ...trigger, id: "trg-2", repoUrl: "https://gitlab.com/g/outro", ownerId: "bia", can: ["trigger:view"] },
  ])
  const user = userEvent.setup()
  renderWithQuery(<Triggers />)
  await user.click(await screen.findByRole("button", { name: /^Trabalho: trocar a conta de código/ }))
  expect(screen.queryByRole("button", { name: /^(?!Duplicar).*outro/ })).toBeNull()
  const save = await screen.findByRole("button", { name: "Salvar" })
  expect(save).toBeDisabled()
  await user.click(await screen.findByRole("combobox", { name: "Conta de código" }))
  await user.click(await screen.findByRole("option", { name: "Pessoal" }))
  await user.click(save)
  await waitFor(() => expect(api.updateTrigger).toHaveBeenCalledWith("trg-1", { connectionId: "con-pessoal" }))
})

it("não troca para a conta que a lista não libera, e diz antes", async () => {
  const blocked = "o time não deixa os agentes trabalharem em gitlab.com/g/p; quem administra pode liberá-lo"
  api.listConnections.mockResolvedValue([account(), PERSONAL_ACCOUNT])
  api.matchConnection.mockImplementation(async (_url: string, { connectionId }: { connectionId: string }) => ({
    connectionId: "con-trabalho",
    reason: "",
    blocked: connectionId === "con-pessoal" ? blocked : "",
    candidates: [account(), PERSONAL_ACCOUNT],
  }))
  api.listTriggers.mockResolvedValue([{ ...trigger, connectionId: "con-trabalho", teamId: "team-web" }])
  const user = userEvent.setup()
  renderWithQuery(<Triggers />)
  await user.click(await screen.findByRole("button", { name: /^Trabalho: trocar a conta de código/ }))
  await user.click(await screen.findByRole("combobox", { name: "Conta de código" }))
  await user.click(await screen.findByRole("option", { name: "Pessoal" }))
  expect(await screen.findByText(`${blocked}.`)).toBeInTheDocument()
  expect(screen.getByRole("button", { name: "Salvar" })).toBeDisabled()
  expect(api.matchConnection).toHaveBeenLastCalledWith(trigger.repoUrl, {
    teamId: "team-web",
    connectionId: "con-pessoal",
    // O gatilho já existe: a conta do time não entra sozinha nele.
    unattended: true,
    existing: true,
  })
})

it("avisa que a conta do gatilho foi apagada, sem escolher outra sozinho", async () => {
  api.listTriggers.mockResolvedValue([{ ...trigger, connectionId: "con-apagada" }])
  const user = userEvent.setup()
  const view = renderWithQuery(<Triggers />)
  await user.click(await screen.findByRole("button", { name: /^Conta de código apagada/ }))
  expect(await screen.findByText(/A conta que era usada não está mais disponível/)).toBeInTheDocument()
  expect(screen.getByRole("combobox", { name: "Conta de código" })).toHaveTextContent("Escolha a conta")
  expect(screen.getByRole("button", { name: "Salvar" })).toBeDisabled()
  view.unmount()

  api.listConnections.mockResolvedValue([])
  api.matchConnection.mockResolvedValue({ connectionId: "", reason: "not_connected", candidates: [] })
  renderWithQuery(<Triggers />)
  await user.click(await screen.findByRole("button", { name: /^Conta de código apagada/ }))
  expect(await screen.findByText(/Nenhuma outra conta é deste servidor/)).toBeInTheDocument()
})

it("duplica um gatilho só depois de a pessoa aceitar que ele nasce ligado", async () => {
  api.listTriggers.mockResolvedValue([{ ...trigger, allowedUsers: ["bia"], instructions: "Corrija", warm: 2 }])
  api.createTrigger.mockResolvedValue({ ...trigger, id: "trg-2", secret: "novo" })
  renderWithQuery(<Triggers />)
  await rowAction("gatilho de gitlab.com/g/p", "Duplicar")
  const form = within(screen.getByRole("form", { name: "Duplicar o gatilho de gitlab.com/g/p" }))
  expect(form.getByLabelText("Repositório")).toHaveFocus()
  const create = form.getByRole("button", { name: "Criar gatilho" })
  await screen.findByText(/A URL e o token não vêm junto/)
  expect(create).toBeDisabled()
  await userEvent.click(form.getByRole("checkbox", { name: "Criar já ligado" }))
  expect(create).toBeEnabled()
  await userEvent.click(create)
  await waitFor(() => expect(api.createTrigger).toHaveBeenCalled())
  const sent = api.createTrigger.mock.calls[0][0]
  expect(sent).toMatchObject({ repoUrl: trigger.repoUrl, allowedUsers: ["bia"], instructions: "Corrija" })
  expect(sent).not.toHaveProperty("warm")
  await waitFor(() => expect(screen.queryByRole("form", { name: /Duplicar/ })).toBeNull())
})

it("na cópia do gatilho de uma ferramenta, o foco vai para o nome", async () => {
  api.listTriggers.mockResolvedValue([{ ...trigger, provider: "grafana", name: "Alertas" }])
  renderWithQuery(<Triggers />)
  await userEvent.click(await screen.findByRole("button", { name: /^Mais ações de gatilho/ }))
  await userEvent.click(await screen.findByRole("menuitem", { name: "Duplicar" }))
  expect(screen.getByLabelText("Nome")).toHaveFocus()
  expect(screen.getByLabelText("Nome")).toHaveValue("Alertas (cópia)")
  await userEvent.keyboard("{Escape}")
  expect(screen.queryByRole("form")).toBeNull()
})

const robot = {
  ...account({ id: "con-robo", name: "Robô da Web", username: "acme-bot" }),
  teamId: TEAM_WEB.id,
  repositories: { all: false, only: ["gitlab.com/g"] },
}
const ofTeam = { ...trigger, teamId: TEAM_WEB.id, teamAccount: "acme-bot", connectionId: robot.id }

/** O time Web com o robô, que a plataforma escolhe num gatilho novo. */
function withRobot(mine = [account()]) {
  api.listConnections.mockResolvedValue(mine)
  api.listTeamAccounts.mockResolvedValue({ rules: { enabled: true, anyRepo: false }, items: [robot] })
  api.matchConnection.mockImplementation(async (_url: string, { teamId }: { teamId: string }) => ({
    connectionId: teamId ? robot.id : (mine[0]?.id ?? ""),
    reason: "",
    blocked: "",
    candidates: teamId ? [...mine, robot] : mine,
  }))
}

async function newOfTeam() {
  const { user, form } = await openForm({ teams: [TEAM_WEB] })
  await user.type(form.getByLabelText("Repositório"), "https://gitlab.com/g/p")
  await user.click(form.getByLabelText("Quem vê"))
  await user.click(await screen.findByRole("option", { name: "Time Web" }))
  return { user, form }
}

it("no cadastro, diz com que conta o gatilho age e quem o comanda", async () => {
  withRobot()
  const { user, form } = await newOfTeam()
  expect(await form.findByText(/O agente trabalha como @acme-bot. O MR ou PR diz a pedido de quem foi/)).toBeVisible()
  expect(await form.findByText("@ana")).toBeVisible()
  await user.type(form.getByLabelText("Quem mais pode acionar"), "caio, Acme-Bot")
  expect(form.getByText("@ana, @caio")).toBeVisible()
  expect(form.getByText(/é conta do time e não comanda/)).toHaveTextContent("@Acme-Bot")
  expect(form.getByRole("button", { name: "Criar gatilho" })).toBeEnabled()
})

it("sem ninguém que comande, diz o que fazer e não cria", async () => {
  withRobot([])
  const { user, form } = await newOfTeam()
  expect(await form.findByText(/Conecte a sua conta pessoal do GitLab/)).toBeVisible()
  const create = form.getByRole("button", { name: "Criar gatilho" })
  expect(create).toBeDisabled()
  await user.type(form.getByLabelText("Quem mais pode acionar"), "acme-bot")
  expect(create).toBeDisabled()
  await user.type(form.getByLabelText("Quem mais pode acionar"), ", caio")
  expect(create).toBeEnabled()
})

it("na lista, o dono vê a conta do time e quem comanda", async () => {
  withRobot()
  api.listTriggers.mockResolvedValue([
    { ...ofTeam, allowedUsers: ["caio", "acme-bot"], commanders: ["ana", "caio"], ignoredUsers: ["acme-bot"] },
  ])
  const user = userEvent.setup()
  renderWithQuery(<Triggers />, { teams: [TEAM_WEB] })
  expect(await screen.findByRole("button", { name: /^@acme-bot · conta do time: trocar/ })).toBeVisible()
  expect(screen.getByText(/é conta do time e não comanda/)).toBeVisible()
  await user.click(screen.getAllByRole("button", { name: /^@ana e mais 1: mudar quem aciona/ })[0])
  const field = await screen.findByLabelText("Quem mais pode acionar")
  expect(await screen.findByText("@ana, @caio")).toBeVisible()
  await user.clear(field)
  expect(await screen.findByText("@ana")).toBeVisible()
  expect(screen.getByRole("button", { name: "Salvar" })).toBeEnabled()
})

it("na lista, um colega vê a conta do time, e não os usuários do dono", async () => {
  api.listTriggers.mockResolvedValue([
    {
      ...ofTeam,
      connectionId: undefined,
      ownerId: "bia",
      allowedUsers: ["caio", "acme-bot"],
      ignoredUsers: ["acme-bot"],
      can: ["trigger:view"],
    },
  ])
  renderWithQuery(<Triggers />, { teams: [TEAM_WEB] })
  expect(await screen.findByText(/Age como/)).toHaveTextContent("Age como @acme-bot, conta do time")
  expect(screen.getAllByText("Dono e mais 1")).not.toHaveLength(0)
})

it("não passa para a conta do time sem ninguém que comande", async () => {
  withRobot()
  api.listTriggers.mockResolvedValue([{ ...trigger, teamId: TEAM_WEB.id, connectionId: "con-trabalho" }])
  const user = userEvent.setup()
  renderWithQuery(<Triggers />, { teams: [TEAM_WEB] })
  await user.click(await screen.findByRole("button", { name: /^Trabalho: trocar a conta/ }))
  expect(await screen.findByText(/só o usuário da conta nova aciona/)).toBeVisible()
  await user.click(await screen.findByRole("combobox", { name: "Conta de código" }))
  await user.click(await screen.findByRole("option", { name: "Robô da Web" }))
  expect(await screen.findByText("@ana")).toBeVisible()
  expect(screen.queryByText(/só o usuário da conta nova aciona/)).toBeNull()
  await user.click(screen.getByRole("button", { name: "Salvar" }))
  await waitFor(() => expect(api.updateTrigger).toHaveBeenCalledWith("trg-1", { connectionId: "con-robo" }))
})

it("a cópia do gatilho de um colega traz a conta do time, entre duas", async () => {
  withRobot([])
  const other = { ...robot, id: "con-robo-2", name: "Outro robô", username: "outro-bot" }
  api.matchConnection.mockResolvedValue({
    connectionId: "",
    reason: "connection_ambiguous",
    blocked: "",
    candidates: [other, robot],
  })
  api.listTriggers.mockResolvedValue([{ ...ofTeam, connectionId: undefined, ownerId: "bia", can: ["trigger:view"] }])
  api.createTrigger.mockResolvedValue({ ...ofTeam, id: "trg-2", secret: "novo" })
  const user = userEvent.setup()
  renderWithQuery(<Triggers />, { teams: [TEAM_WEB] })
  await user.click(await screen.findByRole("button", { name: "Duplicar gatilho de gitlab.com/g/p" }))
  expect(await screen.findByText(/O agente trabalha como @acme-bot/)).toBeVisible()
  await user.type(screen.getByLabelText("Quem mais pode acionar"), "ana")
  await user.click(screen.getByRole("checkbox", { name: "Criar já ligado" }))
  await user.click(screen.getByRole("button", { name: "Criar gatilho" }))
  await waitFor(() =>
    expect(api.createTrigger.mock.calls[0][0]).toMatchObject({ connectionId: "con-robo", teamId: TEAM_WEB.id })
  )
})

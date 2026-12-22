import { screen, waitFor, within } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { beforeEach, expect, it, vi } from "vitest"

import { OWNER_CAN, TEAM_WEB, renderWithQuery } from "@/test/render"
import { Triggers } from "./trigger-list"

const { api, toast } = vi.hoisted(() => ({
  api: {
    listTriggers: vi.fn(),
    listBlueprints: vi.fn(),
    getGitLab: vi.fn(),
    getGitHub: vi.fn(),
    createTrigger: vi.fn(),
    deleteTrigger: vi.fn(),
    listAgents: vi.fn(),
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
  api.getGitLab.mockResolvedValue({ configured: true, baseUrl: "https://gitlab.com", username: "ana" })
  api.getGitHub.mockResolvedValue({ configured: false, baseUrl: "https://github.com", username: "" })
})

async function openForm() {
  const user = userEvent.setup()
  renderWithQuery(<Triggers />)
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
  expect(await form.findByText(/conta do GitHub ainda não está conectada/)).toBeInTheDocument()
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
  await user.click(await screen.findByRole("button", { name: "Remover gatilho de gitlab.com/g/p" }))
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
  expect(screen.getAllByRole("button").map((b) => b.textContent)).toEqual(["Novo gatilho"])
})

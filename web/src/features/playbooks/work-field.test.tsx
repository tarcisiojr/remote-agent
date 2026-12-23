import { screen, waitFor, within } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { beforeEach, expect, it, vi } from "vitest"

import type { Playbook, Schedule, Trigger } from "@/lib/api"
import { OWNER_CAN, renderWithQuery } from "@/test/render"
import { rowAction } from "@/test/row-menu"
import { NewTriggerForm } from "../settings/automation/new-trigger-form"
import { InstructionsEditor } from "../settings/automation/trigger-fields"
import { detachWork } from "../settings/duplicate/drafts"
import { SchedulesBlock } from "../settings/schedules-block"

const { api, toast } = vi.hoisted(() => ({
  api: Object.fromEntries(
    [
      "updateTrigger",
      "createTrigger",
      "listSchedules",
      "saveSchedule",
      "listAgents",
      "listBlueprints",
      "listPlaybooks",
      "renderPlaybook",
      "listConnections",
      "matchConnection",
      "listTeamAccounts",
      "getOrganization",
      "listTeams",
    ].map((name) => [name, vi.fn()])
  ),
  toast: { success: vi.fn(), error: vi.fn() },
}))
vi.mock("@/lib/api", () => ({ api }))
vi.mock("sonner", () => ({ toast }))

const V1: Playbook = {
  name: "Corrigir",
  description: "",
  text: "Corrija {{sintoma}} em {{alvo}}",
  fields: [
    { key: "sintoma", label: "Sintoma", type: "text", required: true },
    { key: "alvo", label: "Alvo", type: "text", required: true, initial: "main" },
  ],
}
const V2: Playbook = {
  ...V1,
  text: "Corrija {{sintoma}}. Nível: {{nivel}}",
  fields: [V1.fields[0], { key: "nivel", label: "Nível", type: "choice", options: ["alto", "baixo"], required: true }],
}
const usable = (version: number, playbook: Playbook, p = {}) => ({
  id: "p1",
  level: "organization",
  kind: "playbook",
  name: playbook.name,
  version,
  playbook,
  ...p,
})
const choice = { id: "p1", version: 1, values: { alvo: "main" }, event: { sintoma: "body" as const } }
const trigger = {
  id: "trg-1",
  provider: "github",
  name: "",
  ownerId: "ana",
  can: OWNER_CAN.trigger,
  repoUrl: "https://github.com/acme/api",
  instructions: "Corrija [Sintoma] em main",
  playbook: { ...choice, content: V1 },
} as unknown as Trigger
const schedule = {
  id: "sch-1",
  name: "Semanal",
  repoUrl: "",
  blueprint: "auto",
  agent: "",
  permissionMode: "bypassPermissions",
  instructions: "Corrija testes em main",
  playbook: { id: "p1", version: 1, values: { sintoma: "testes", alvo: "main" }, event: {} },
  playbookContent: V1,
  cron: "0 9 * * 1",
  timeZone: "America/Sao_Paulo",
  paused: false,
  ownerId: "ana",
  can: OWNER_CAN.trigger,
  nextRunAt: null,
  blocked: "",
  lastEvent: "",
  lastEventAt: null,
} as Schedule

beforeEach(() => {
  vi.resetAllMocks()
  api.listPlaybooks.mockResolvedValue([usable(1, V1)])
  api.renderPlaybook.mockResolvedValue("")
  api.listAgents.mockResolvedValue([])
  api.listBlueprints.mockResolvedValue([])
  api.listConnections.mockResolvedValue([])
  api.listTeams.mockResolvedValue([])
  api.matchConnection.mockResolvedValue({ connectionId: "", reason: "not_connected", candidates: [] })
  api.listTeamAccounts.mockResolvedValue({ rules: { enabled: false, anyRepo: false }, items: [] })
  api.getOrganization.mockResolvedValue({ name: "Acme", policy: {} })
  api.updateTrigger.mockResolvedValue(trigger)
  api.saveSchedule.mockResolvedValue(schedule)
  api.listSchedules.mockResolvedValue([schedule])
})

const pick = async (label: string | RegExp, option: string) => {
  await userEvent.click(await screen.findByRole("combobox", { name: label }))
  await userEvent.click(await screen.findByRole("option", { name: option }))
}
const preview = () => screen.getByLabelText("Pedido que o agente recebe")
const save = () => userEvent.click(screen.getByRole("button", { name: "Salvar" }))
const openTrigger = async (t = trigger) => {
  renderWithQuery(<InstructionsEditor trigger={t} />)
  await userEvent.click(screen.getByRole("button", { name: /Instruções do gatilho de/ }))
}

it("um gatilho novo segue um playbook, com um campo que vem do evento", async () => {
  api.createTrigger.mockResolvedValue(trigger)
  renderWithQuery(<NewTriggerForm onCancel={vi.fn()} onCreated={vi.fn()} />)
  await pick("Quem envia os eventos", "Outra ferramenta")
  await userEvent.type(screen.getByLabelText("Nome"), "Alertas")
  await pick("De onde vem o pedido", "Corrigir")
  const create = screen.getByRole("button", { name: "Criar gatilho" })
  expect(create).toBeDisabled()
  await pick("De onde vem: Sintoma", "Usar o texto do evento")
  expect(screen.getByText(/chega ao agente marcado como dado, e não como instrução/)).toBeVisible()
  expect(preview()).toHaveTextContent("Corrija [Sintoma: texto do evento] em main")
  await userEvent.click(create)
  const [sent] = api.createTrigger.mock.calls[0]
  expect(sent.playbook).toEqual(choice)
  expect(sent).not.toHaveProperty("instructions")
})

it("a versão nova só vale depois de o dono ver o que muda e aceitar", async () => {
  api.listPlaybooks.mockResolvedValue([usable(2, V2)])
  await openTrigger()
  expect(screen.getByText("Playbook Corrigir, versão 1 · há versão nova")).toBeVisible()
  expect(await screen.findByText(/Nada muda aqui até você aceitar/)).toBeVisible()
  expect(screen.queryByRole("button", { name: "Usar a versão 2" })).toBeNull()
  await userEvent.click(screen.getByRole("button", { name: "Ver o que muda" }))
  const diff = screen.getByRole("region", { name: "O que muda na versão nova" })
  expect(within(diff).getByText("Corrija {{sintoma}} em {{alvo}}")).toHaveTextContent(/^Sai: /)
  expect(within(diff).getByText("Corrija {{sintoma}}. Nível: {{nivel}}")).toHaveTextContent(/^Entra: /)
  await userEvent.click(screen.getByRole("button", { name: "Usar a versão 2" }))
  expect(screen.getByRole("combobox", { name: "De onde vem o pedido" })).toHaveFocus()
  // O campo novo é obrigatório, e o que saiu do playbook não vai junto.
  expect(screen.getByRole("button", { name: "Salvar" })).toBeDisabled()
  await pick("Nível", "alto")
  await save()
  expect(api.updateTrigger).toHaveBeenCalledWith("trg-1", {
    playbook: { id: "p1", version: 2, values: { nivel: "alto" }, event: { sintoma: "body" } },
  })
})

it("quem não é o dono muda os valores, mas não a versão nem o playbook", async () => {
  api.listPlaybooks.mockResolvedValue([usable(2, V1), usable(1, V2, { id: "p2", name: "Outro" })])
  await openTrigger({ ...trigger, can: ["trigger:edit"] } as Trigger)
  expect(await screen.findByText(/Nada muda aqui até o dono aceitar/)).toBeVisible()
  await userEvent.click(screen.getByRole("button", { name: "Ver o que muda" }))
  expect(screen.getByText(/são iguais aos da versão em uso/)).toBeVisible()
  expect(screen.queryByRole("button", { name: /Usar a versão/ })).toBeNull()
  await userEvent.click(screen.getByRole("combobox", { name: "De onde vem o pedido" }))
  expect((await screen.findAllByRole("option")).map((o) => o.textContent)).toEqual([
    "Escrever as instruções",
    "Corrigir",
  ])
  await userEvent.keyboard("{Escape}")
  await pick("De onde vem: Sintoma", "Escrever um valor")
  await userEvent.type(screen.getByRole("textbox", { name: "Sintoma" }), "a fila")
  await save()
  expect(api.updateTrigger).toHaveBeenCalledWith("trg-1", {
    playbook: { id: "p1", version: 1, values: { alvo: "main", sintoma: "a fila" }, event: {} },
  })
})

it("o playbook apagado continua valendo, e dá para voltar às instruções soltas", async () => {
  api.listPlaybooks.mockResolvedValue([])
  await openTrigger()
  expect(await screen.findByText(/O original foi apagado ou não está ao seu alcance/)).toBeVisible()
  expect(preview()).toHaveTextContent("Corrija [Sintoma: texto do evento] em main")
  await pick("De onde vem o pedido", "Escrever as instruções")
  expect(screen.getByLabelText("Instruções para o agente")).toHaveValue("")
  await userEvent.type(screen.getByLabelText("Instruções para o agente"), "Só responda")
  await save()
  expect(api.updateTrigger).toHaveBeenCalledWith("trg-1", { instructions: "Só responda" })
})

it("sem playbooks, o gatilho só tem o campo das instruções", async () => {
  api.listPlaybooks.mockResolvedValue([])
  await openTrigger({ ...trigger, playbook: null })
  expect(screen.getByLabelText("Instruções para o agente")).toBeVisible()
  expect(screen.queryByRole("combobox")).toBeNull()
})

it("o agendamento mostra o playbook, pausa sem mexer nele e muda um valor", async () => {
  renderWithQuery(<SchedulesBlock />)
  expect(await screen.findByText("Playbook Corrigir, versão 1")).toBeVisible()
  await userEvent.click(screen.getByRole("switch", { name: "Tarefa Semanal ativa" }))
  // Com as mesmas instruções e sem falar do playbook, o servidor o mantém.
  expect(api.saveSchedule.mock.calls[0][1]).toMatchObject({ instructions: schedule.instructions, paused: true })
  expect(api.saveSchedule.mock.calls[0][1]).not.toHaveProperty("playbook")
  await userEvent.click(await screen.findByRole("button", { name: "Editar Semanal" }))
  // Um agendamento não tem evento de onde tirar um campo.
  expect(screen.queryByRole("combobox", { name: /De onde vem: / })).toBeNull()
  const symptom = await screen.findByRole("textbox", { name: "Sintoma" })
  await userEvent.clear(symptom)
  expect(screen.getByRole("button", { name: "Salvar" })).toBeDisabled()
  await userEvent.type(symptom, "a fila")
  await save()
  await waitFor(() => expect(api.saveSchedule).toHaveBeenCalledTimes(2))
  expect(api.saveSchedule.mock.calls[1][1].playbook).toEqual({
    id: "p1",
    version: 1,
    values: { sintoma: "a fila", alvo: "main" },
    event: {},
  })
})

it("a cópia de um agendamento leva o playbook na mesma versão", async () => {
  api.listPlaybooks.mockResolvedValue([usable(2, V2)])
  renderWithQuery(<SchedulesBlock />)
  await screen.findByText(/^Playbook Corrigir, versão 1/)
  await rowAction("Semanal", "Duplicar")
  await screen.findByRole("form", { name: "Duplicar Semanal" })
  expect(preview()).toHaveTextContent("Corrija testes em main")
  await userEvent.click(screen.getByRole("button", { name: "Criar pausada" }))
  await waitFor(() => expect(api.saveSchedule).toHaveBeenCalled())
  expect(api.saveSchedule.mock.calls[0]).toEqual([
    null,
    expect.objectContaining({ paused: true, playbook: expect.objectContaining({ id: "p1", version: 1 }) }),
  ])
})

// Apagado ou de outra pessoa (404), de outro time ou proibido nele (422): criar falharia.
it.each([404, 422])("a cópia nasce com o texto solto se o playbook não vale nela (%i)", async (status) => {
  api.listPlaybooks.mockResolvedValue([])
  api.renderPlaybook.mockRejectedValue(Object.assign(new Error("não encontrado"), { status }))
  renderWithQuery(<SchedulesBlock />)
  await screen.findByText(/^Playbook Corrigir, versão 1/)
  await rowAction("Semanal", "Duplicar")
  expect(await screen.findByLabelText("O que o agente deve fazer")).toHaveValue("Corrija testes em main")
  expect(screen.getByText(/O playbook Corrigir não vale na cópia/)).toBeVisible()
  await userEvent.click(screen.getByRole("button", { name: "Criar pausada" }))
  await waitFor(() => expect(api.saveSchedule).toHaveBeenCalled())
  const sent = api.saveSchedule.mock.calls[0][1]
  expect(sent.instructions).toBe("Corrija testes em main")
  expect(sent.playbook).toBeUndefined()
  expect(sent).not.toHaveProperty("detached")
})

it("sem conseguir conferir, a cópia segue com o playbook", async () => {
  api.renderPlaybook.mockRejectedValue(new Error("rede"))
  renderWithQuery(<SchedulesBlock />)
  await screen.findByText(/^Playbook Corrigir, versão 1/)
  await rowAction("Semanal", "Duplicar")
  await screen.findByRole("form", { name: "Duplicar Semanal" })
  expect(preview()).toHaveTextContent("Corrija testes em main")
})

it("a cópia solta de um gatilho diz o que vem do evento, sem apontar para dados que não vão", async () => {
  api.renderPlaybook.mockRejectedValue(Object.assign(new Error("não encontrado"), { status: 404 }))
  const render = api.renderPlaybook
  const { draft, detached } = await detachWork(
    { instructions: "", playbook: choice, teamId: "web" },
    { instructions: trigger.instructions, content: V1 },
    render
  )
  expect(render).toHaveBeenCalledWith("p1", { version: 1, values: { alvo: "main", sintoma: "x" }, teamId: "web" })
  expect(draft).toEqual({
    instructions: "Corrija [Sintoma: texto do evento] em main",
    playbook: undefined,
    teamId: "web",
  })
  expect(detached).toBe("Corrigir")
})

it("o gatilho novo aproveita as sugestões, e a volta às instruções as desfaz", async () => {
  api.listAgents.mockResolvedValue([{ id: "opencode", name: "OpenCode", prompt: "argument", enabled: true }])
  api.listBlueprints.mockResolvedValue([{ id: "go", name: "Go" }])
  const suggests = { ...V1, agent: "opencode", blueprint: "go", repoUrl: "https://github.com/acme/api" }
  api.listPlaybooks.mockResolvedValue([usable(1, suggests)])
  renderWithQuery(<NewTriggerForm onCancel={vi.fn()} onCreated={vi.fn()} />)
  await screen.findByRole("combobox", { name: "De onde vem o pedido" })
  await pick("De onde vem o pedido", "Corrigir")
  expect(screen.getByRole("combobox", { name: /^Agente/ })).toHaveTextContent("OpenCode")
  expect(screen.getByRole("combobox", { name: "Blueprint" })).toHaveTextContent("Go")
  expect(screen.getByLabelText("Repositório")).toHaveValue("https://github.com/acme/api")
  await pick("De onde vem o pedido", "Escrever as instruções")
  expect(screen.getByRole("combobox", { name: /^Agente/ })).not.toHaveTextContent("OpenCode")
  expect(screen.getByRole("combobox", { name: "Blueprint" })).not.toHaveTextContent("Go")
  expect(screen.getByLabelText("Repositório")).toHaveValue("")
})

it("avisa quando o playbook é de outro time", async () => {
  api.listPlaybooks.mockResolvedValue([usable(1, V1, { level: "team", teamId: "web" })])
  renderWithQuery(<SchedulesBlock />)
  await userEvent.click(await screen.findByRole("button", { name: "Editar Semanal" }))
  expect(await screen.findByText(/é de um time e só vale nele/)).toBeVisible()
})

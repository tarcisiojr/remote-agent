import { screen, waitFor, within } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { beforeEach, expect, it, vi } from "vitest"

import { ApiError, type HandoffOffer, type HandoffOverview, type TeamMember, type WorkspaceChanges } from "@/lib/api"
import { effectiveSharing } from "@/lib/sharing"
import type { SandboxView } from "@/features/sessions/model"
import { OWNER_CAN, renderWithQuery, TEAM_WEB } from "@/test/render"
import { HandoffDialog } from "./handoff-dialog"

const { api, toast } = vi.hoisted(() => ({
  api: {
    getHandoff: vi.fn(),
    getChanges: vi.fn(),
    offerHandoff: vi.fn(),
    cancelHandoff: vi.fn(),
    listTeamMembers: vi.fn(),
  },
  toast: { success: vi.fn(), error: vi.fn() },
}))
vi.mock("sonner", () => ({ toast }))
vi.mock("@/lib/api", async (importOriginal) => ({ ...(await importOriginal<object>()), api }))

const sandbox = (p: Partial<SandboxView> = {}): SandboxView => ({
  id: "sbx-1",
  title: "Login",
  label: "Login",
  state: "running",
  connected: true,
  repoUrl: "https://git.example.com/acme/loja",
  branch: "main",
  saveWip: false,
  teamId: TEAM_WEB.id,
  sessions: [],
  ports: [],
  can: OWNER_CAN.sandbox,
  ...p,
})
const changes = (p: Partial<WorkspaceChanges> = {}): WorkspaceChanges => ({
  repo: true,
  branch: "login",
  sent: "a1b2c3d4e5",
  commits: [{ hash: "a", at: "2026-12-22T10:00:00Z", subject: "Valida a senha" }],
  files: [],
  activity: [],
  unsent: { commits: 0, files: 0, stashes: 0 },
  ...p,
})
const offer: HandoffOffer = {
  id: "hof-1",
  name: "Bia",
  email: "bia@x.com",
  branch: "login",
  commit: "a1b2c3d4e5",
  createdAt: "2026-12-22T10:00:00Z",
  expiresAt: "2099-12-29T10:00:00Z",
}
const overview = (p: Partial<HandoffOverview> = {}): HandoffOverview => ({ policy: effectiveSharing(), ...p })
const member = (userId: string, name: string): TeamMember => ({
  userId,
  name,
  email: `${userId}@x.com`,
  role: "member",
})

beforeEach(() => {
  vi.resetAllMocks()
  api.getHandoff.mockResolvedValue(overview())
  api.getChanges.mockResolvedValue(changes())
  api.listTeamMembers.mockResolvedValue([member("ana", "Ana"), member("bia", "Bia"), member("caio", "Caio")])
})

function open(s = sandbox(), teams = [TEAM_WEB]) {
  renderWithQuery(<HandoffDialog sandbox={s} open onOpenChange={vi.fn()} />, { teams })
  return within(screen.getByRole("dialog", { name: "Passar adiante" }))
}

async function pick(panel: ReturnType<typeof within>, name: string) {
  await userEvent.click(await panel.findByLabelText("Para quem"))
  await userEvent.click(await screen.findByRole("option", { name }))
}

it("oferece o branch e o resumo a uma pessoa do time, e passa a esperar", async () => {
  api.offerHandoff.mockResolvedValue(offer)
  const panel = open()
  const summary = await panel.findByLabelText<HTMLTextAreaElement>("Resumo")
  expect(summary.value).toContain("Login\n\nFeito:\n- Valida a senha")
  expect(panel.getByText(/Não vão: a conversa, as suas contas, as variáveis/)).toBeTruthy()
  const submit = panel.getByRole("button", { name: "Oferecer" })
  expect(submit).toBeDisabled()
  await pick(panel, "Bia")
  await userEvent.clear(summary)
  expect(submit).toBeDisabled()
  await userEvent.type(summary, "Falta o teste")
  api.getHandoff.mockResolvedValue(overview({ offer }))
  await userEvent.click(submit)
  expect(api.offerHandoff).toHaveBeenCalledWith("sbx-1", {
    email: "bia@x.com",
    branch: "login",
    commit: "a1b2c3d4e5",
    summary: "Falta o teste",
    leaveUnsent: undefined,
  })
  expect(await panel.findByText(/Esperando a resposta de Bia, até 29\/12/)).toBeTruthy()
})

it("cancela a oferta que espera, mesmo com a sandbox desligada", async () => {
  api.getHandoff.mockResolvedValue(overview({ offer }))
  api.cancelHandoff.mockResolvedValue(undefined)
  const panel = open(sandbox({ state: "suspended" }))
  const cancel = await panel.findByRole("button", { name: "Cancelar oferta" })
  api.getHandoff.mockResolvedValue(overview())
  await userEvent.click(cancel)
  expect(api.cancelHandoff).toHaveBeenCalledWith("sbx-1")
  expect(await panel.findByText(/Retome a sandbox/)).toBeTruthy()
  expect(api.getChanges).not.toHaveBeenCalled()
})

it.each([
  ["há arquivos", { commits: 0, files: 2, stashes: 0 }, "2 arquivos só existem nesta sandbox e não vão."],
  ["não se sabe", undefined, "Não foi possível conferir se falta enviar algo."],
])("pede confirmação quando %s", async (_, unsent, text) => {
  api.getChanges.mockResolvedValue(changes({ unsent }))
  api.offerHandoff.mockResolvedValue(offer)
  const panel = open()
  await pick(panel, "Bia")
  expect(panel.getByText(text)).toBeTruthy()
  expect(panel.getByRole("button", { name: "Oferecer" })).toBeDisabled()
  await userEvent.click(panel.getByRole("checkbox", { name: "Passar assim mesmo" }))
  await userEvent.click(panel.getByRole("button", { name: "Oferecer" }))
  expect(api.offerHandoff).toHaveBeenCalledWith("sbx-1", expect.objectContaining({ leaveUnsent: true }))
})

it("a confirmação vale para o que a pessoa viu, e o texto fica depois de uma recusa", async () => {
  api.getChanges.mockResolvedValue(changes({ unsent: { commits: 0, files: 1, stashes: 0 } }))
  api.offerHandoff.mockRejectedValue(
    new ApiError(409, "branch_changed", "o branch mudou desde que você abriu esta tela")
  )
  const panel = open()
  await pick(panel, "Bia")
  await userEvent.type(panel.getByLabelText("Resumo"), "escrito por mim")
  await userEvent.click(panel.getByRole("checkbox"))
  api.getChanges.mockResolvedValue(changes({ sent: "ffff", unsent: { commits: 3, files: 1, stashes: 0 } }))
  await userEvent.click(panel.getByRole("button", { name: "Oferecer" }))
  expect(await panel.findByText(/o branch mudou desde/i)).toBeTruthy()
  expect(await panel.findByText(/3 commits e 1 arquivo/)).toBeTruthy()
  expect(panel.getByRole("checkbox")).not.toBeChecked()
  expect(panel.getByLabelText<HTMLTextAreaElement>("Resumo").value).toContain("escrito por mim")
})

it("branch que o servidor não tem bloqueia, até ser enviado", async () => {
  api.getChanges.mockResolvedValue(changes({ sent: "" }))
  const panel = open()
  await pick(panel, "Bia")
  expect(panel.getByText(/ainda não tem o branch login/)).toBeTruthy()
  expect(panel.queryByRole("checkbox")).toBeNull()
  expect(panel.getByRole("button", { name: "Oferecer" })).toBeDisabled()
  api.getChanges.mockResolvedValue(changes())
  await userEvent.click(panel.getByRole("button", { name: "Conferir de novo" }))
  await waitFor(() => expect(panel.getByRole("button", { name: "Oferecer" })).toBeEnabled())
})

it("avisa que o agente ainda trabalha", async () => {
  const session = { name: "a", input: "busy" } as SandboxView["sessions"][number]
  expect(await open(sandbox({ sessions: [session] })).findByText(/O agente ainda está trabalhando/)).toBeTruthy()
})

it("pelo e-mail, só quando a política deixa sair do time", async () => {
  api.getHandoff.mockResolvedValue(overview({ policy: effectiveSharing({ outsideTeam: true }) }))
  api.offerHandoff.mockResolvedValue({ ...offer, name: "Duda" })
  const panel = open(sandbox({ teamId: undefined }), [])
  await userEvent.type(await panel.findByLabelText("E-mail"), " duda@x.com ")
  await userEvent.click(panel.getByRole("button", { name: "Oferecer" }))
  expect(api.offerHandoff).toHaveBeenCalledWith("sbx-1", expect.objectContaining({ email: "duda@x.com" }))
})

it("explica quando não dá para passar", async () => {
  api.getHandoff.mockResolvedValue(overview({ blocked: "A organização não deixa passar o trabalho adiante." }))
  expect(await open().findByText("A organização não deixa passar o trabalho adiante.")).toBeTruthy()
  expect(api.getChanges).not.toHaveBeenCalled()
})

it("sem ninguém para receber, diz por quê", async () => {
  expect(await open(sandbox(), []).findByText(/não há ninguém para escolher/)).toBeTruthy()
})

it("uma falha ao consultar dá para tentar de novo", async () => {
  api.getHandoff.mockRejectedValueOnce(new Error("fora do ar"))
  api.getChanges.mockRejectedValueOnce(new Error("não respondeu"))
  const panel = open()
  expect(await panel.findByText(/carregar a oferta: fora do ar/)).toBeTruthy()
  await userEvent.click(panel.getByRole("button", { name: "Tentar de novo" }))
  expect(await panel.findByText(/carregar o branch: não respondeu/)).toBeTruthy()
  await userEvent.click(panel.getByRole("button", { name: "Tentar de novo" }))
  expect(await panel.findByLabelText("Resumo")).toBeTruthy()
})

it("mostra o título que vai junto; sem um, o nome do repositório", async () => {
  expect(await open().findByText("Login", { selector: "p" })).toBeTruthy()
  expect(await open(sandbox({ title: "" })).findByText("git.example.com/acme/loja")).toBeTruthy()
})

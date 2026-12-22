import { screen, waitFor, within } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { beforeEach, expect, it, vi } from "vitest"

import { ApiError, type SessionShare, type SessionShares, type TeamMember } from "@/lib/api"
import { effectiveSharing } from "@/lib/sharing"
import { renderWithQuery, TEAM_WEB } from "@/test/render"
import { LoginNotice } from "./login-notice"
import { SharePopover } from "./share-popover"

const { api, toast } = vi.hoisted(() => ({
  api: {
    getSessionShares: vi.fn(),
    shareSession: vi.fn(),
    stopSharing: vi.fn(),
    stopShare: vi.fn(),
    listTeamMembers: vi.fn(),
  },
  toast: { success: vi.fn(), error: vi.fn(), info: vi.fn() },
}))
vi.mock("sonner", () => ({ toast }))
vi.mock("@/lib/api", async (importOriginal) => ({ ...(await importOriginal<object>()), api }))

const now = new Date(2026, 11, 22, 14, 0)
const until = new Date(2026, 11, 22, 16, 0).toISOString()
const share = (p: Partial<SessionShare> = {}): SessionShare => ({
  id: "shr1",
  userId: "duda",
  name: "Duda",
  email: "duda@x.com",
  teamId: TEAM_WEB.id,
  expiresAt: until,
  watching: false,
  ...p,
})
const member = (userId: string, name: string): TeamMember => ({
  userId,
  name,
  email: `${userId}@x.com`,
  role: "member",
})
const overview = (shares: SessionShare[] = [], organization = {}): SessionShares => ({
  policy: effectiveSharing(organization),
  shares,
})

beforeEach(() => {
  vi.resetAllMocks()
  api.getSessionShares.mockResolvedValue(overview())
  api.listTeamMembers.mockResolvedValue([member("ana", "Ana"), member("duda", "Duda"), member("bia", "Bia")])
  api.stopShare.mockResolvedValue(undefined)
  api.stopSharing.mockResolvedValue(undefined)
})

const button = (name: string | RegExp = "Compartilhar") => screen.findByRole("button", { name })

async function open(teamIds: string[] = [], teams = [TEAM_WEB]) {
  renderWithQuery(<SharePopover sandboxId="sbx-1" session="fix" teamIds={teamIds} now={now} />, { teams })
  await userEvent.click(await button(/^Compartilhar/))
  return within(await screen.findByRole("dialog", { name: "Compartilhar sessão" }))
}

async function choose(panel: ReturnType<typeof within>, field: string, option: string) {
  await userEvent.click(await panel.findByLabelText(field))
  await userEvent.click(await screen.findByRole("option", { name: option }))
}

it("convida uma pessoa do time, por duas horas, e avisa dos segredos", async () => {
  api.shareSession.mockResolvedValue([share()])
  const panel = await open()
  expect(await panel.findByText(/Senhas, códigos de login e chaves/)).toBeTruthy()
  expect(panel.getByRole("button", { name: "Compartilhar" })).toBeDisabled()
  await userEvent.click(panel.getByLabelText("Quem pode acompanhar"))
  expect((await screen.findAllByRole("option")).map((o) => o.textContent)).toEqual(["Bia", "Duda", "Todos do time Web"])
  await userEvent.click(screen.getByRole("option", { name: "Duda" }))
  api.getSessionShares.mockResolvedValue(overview([share()]))
  await userEvent.click(panel.getByRole("button", { name: "Compartilhar" }))
  expect(api.shareSession).toHaveBeenCalledWith("sbx-1", "fix", { email: "duda@x.com", seconds: 7200 })
  expect(await panel.findByText("Até 16:00")).toBeTruthy()
  expect(toast.success).toHaveBeenCalledWith("Duda já pode acompanhar")
})

it("convida o time todo com outro prazo e mostra a recusa", async () => {
  api.shareSession.mockRejectedValue(new ApiError(422, "validation_failed", "ninguém deste time pode"))
  const panel = await open()
  await choose(panel, "Quem pode acompanhar", "Duda")
  expect(panel.queryByText(/Quem administra a plataforma fica de fora/)).toBeNull()
  await choose(panel, "Quem pode acompanhar", "Todos do time Web")
  expect(panel.getByText(/Quem administra a plataforma fica de fora/)).toBeTruthy()
  await choose(panel, "Por quanto tempo", "30 minutos")
  await userEvent.click(panel.getByRole("button", { name: "Compartilhar" }))
  expect(api.shareSession).toHaveBeenCalledWith("sbx-1", "fix", { teamId: "team-web", seconds: 1800 })
  await waitFor(() => expect(toast.error).toHaveBeenCalled())
})

it("o e-mail só aparece quando a política deixa sair do time", async () => {
  api.getSessionShares.mockResolvedValue(overview([], { outsideTeam: true }))
  api.shareSession.mockResolvedValue([share(), share({ id: "shr2" })])
  const panel = await open([], [])
  await userEvent.type(await panel.findByLabelText("E-mail"), " eva@x.com ")
  await userEvent.click(panel.getByRole("button", { name: "Compartilhar" }))
  expect(api.shareSession).toHaveBeenCalledWith("sbx-1", "fix", { email: "eva@x.com", seconds: 7200 })
  await waitFor(() => expect(toast.success).toHaveBeenCalledWith("2 pessoas já podem acompanhar"))
})

it("explica quando não há quem convidar", async () => {
  const outro = await open(["team-outro"])
  expect(await outro.findByText(/não há ninguém para convidar/)).toBeTruthy()
  expect(api.listTeamMembers).not.toHaveBeenCalled()
})

it("explica quando a equipe não carregou", async () => {
  api.listTeamMembers.mockRejectedValue(new Error("fora"))
  expect(await (await open()).findByText(/Não foi possível carregar/)).toBeTruthy()
})

it("com a regra desligada, só deixa parar", async () => {
  api.getSessionShares.mockResolvedValue(overview([share()], { watch: false }))
  const panel = await open()
  expect(await panel.findByText("A organização não deixa compartilhar sessões.")).toBeTruthy()
  expect(panel.queryByLabelText("Por quanto tempo")).toBeNull()
  expect(panel.getByRole("button", { name: "Parar de compartilhar com Duda" })).toBeTruthy()
})

it("mostra quem está vendo, avisa uma vez e encerra um ou todos", async () => {
  api.getSessionShares.mockResolvedValue(overview([share({ watching: true }), share({ id: "shr2", name: "Bia" })]))
  const panel = await open()
  expect(toast.info).toHaveBeenCalledExactlyOnceWith("Duda está acompanhando", expect.anything())
  expect(await button("Compartilhar: Duda está acompanhando")).toBeTruthy()
  expect(panel.getByText("Acompanhando, até 16:00")).toBeTruthy()
  await userEvent.click(panel.getByRole("button", { name: "Parar de compartilhar com Duda" }))
  expect(api.stopShare).toHaveBeenCalledWith("sbx-1", "shr1")
  await waitFor(() => expect(toast.success).toHaveBeenCalledWith("Duda não vê mais a sessão"))
  await waitFor(() => expect(panel.getByRole("button", { name: "Parar com todos" })).toBeEnabled())
  await userEvent.click(panel.getByRole("button", { name: "Parar com todos" }))
  expect(api.stopSharing).toHaveBeenCalledWith("sbx-1", "fix")
  expect(toast.info).toHaveBeenCalledOnce()
})

it("junto do login, diz quem pode ver o código e deixa parar", async () => {
  api.getSessionShares.mockResolvedValue(overview([share()]))
  renderWithQuery(<LoginNotice sandboxId="sbx-1" session="fix" />)
  expect(await screen.findByText("Duda pode ver o link e o código de login nesta tela.")).toBeTruthy()
  api.getSessionShares.mockResolvedValue(overview())
  await userEvent.click(await button("Parar de compartilhar"))
  expect(api.stopSharing).toHaveBeenCalledWith("sbx-1", "fix")
  await waitFor(() => expect(screen.queryByRole("status")).toBeNull())
})

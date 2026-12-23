import { act, screen, waitFor, within } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { beforeEach, expect, it, vi } from "vitest"

import { ApiError, type ReceivedHandoff } from "@/lib/api"
import { account, policy, renderWithQuery, TEAM_WEB } from "@/test/render"
import { AcceptDialog } from "./accept-dialog"
import { ReceivedHandoffs } from "./received-handoffs"

const { api, toast } = vi.hoisted(() => ({
  api: {
    listHandoffs: vi.fn(),
    acceptHandoff: vi.fn(),
    refuseHandoff: vi.fn(),
    listBlueprints: vi.fn(),
    getPolicy: vi.fn(),
    matchConnection: vi.fn(),
    getOrganization: vi.fn(),
    listTeams: vi.fn(),
    suspendSandbox: vi.fn(),
  },
  toast: { success: vi.fn(), error: vi.fn() },
}))
vi.mock("sonner", () => ({ toast }))
vi.mock("@/lib/api", async (importOriginal) => ({ ...(await importOriginal<object>()), api }))

const handoff = (p: Partial<ReceivedHandoff> = {}): ReceivedHandoff => ({
  id: "hof-1",
  ownerName: "Ana",
  title: "Corrigir o login",
  repoUrl: "https://git.example.com/acme/loja",
  branch: "login",
  commit: "a1b2c3d4e5",
  summary: "Falta o **teste**\nhttps://example.com",
  createdAt: "2026-12-22T10:00:00Z",
  expiresAt: "2099-12-29T10:00:00Z",
  ...p,
})
const match = (p = {}) => ({ connectionId: "con-trabalho", reason: "", blocked: "", candidates: [account()], ...p })

beforeEach(() => {
  vi.resetAllMocks()
  api.listHandoffs.mockResolvedValue([handoff()])
  api.listBlueprints.mockResolvedValue([{ id: "linux", name: "Linux", source: "builtin" }])
  api.getPolicy.mockResolvedValue(policy())
  api.matchConnection.mockResolvedValue(match())
  api.listTeams.mockResolvedValue([])
  api.getOrganization.mockResolvedValue({ name: "Acme", policy: { maintainersEdit: false } })
  api.acceptHandoff.mockResolvedValue({ id: "sbx-9" })
  api.refuseHandoff.mockResolvedValue(undefined)
})

async function open(teams = [TEAM_WEB]) {
  const onClose = vi.fn()
  renderWithQuery(<AcceptDialog handoffId="hof-1" onClose={onClose} />, { teams })
  const panel = within(await screen.findByRole("dialog"))
  return { panel, onClose }
}
const accept = (panel: ReturnType<typeof within>) => panel.findByRole("button", { name: "Aceitar e criar sandbox" })

it("mostra o resumo como texto puro, com o aviso, e cria a sandbox", async () => {
  const { panel, onClose } = await open([])
  expect(await panel.findByRole("heading", { name: "Ana quer passar este trabalho para você" })).toBeTruthy()
  const summary = panel.getByRole("region", { name: "Resumo de Ana" })
  expect(summary.textContent).toBe("Falta o **teste**\nhttps://example.com")
  expect(within(summary).queryByRole("link")).toBeNull()
  expect(panel.getByText(/O código do branch vai rodar com as suas contas/)).toBeTruthy()
  await userEvent.click(await accept(panel))
  expect(api.acceptHandoff).toHaveBeenCalledWith("hof-1", {
    blueprint: "auto",
    connectionId: undefined,
    teamId: undefined,
    size: undefined,
  })
  await waitFor(() => expect(onClose).toHaveBeenCalled())
})

it("o que é de um time fica nele, sem escolha", async () => {
  api.listHandoffs.mockResolvedValue([handoff({ teams: ["team-web"] })])
  const { panel } = await open()
  expect(await panel.findByText("Fica no time Web, como a de Ana.")).toBeTruthy()
  expect(panel.queryByLabelText("Quem vê")).toBeNull()
  await userEvent.click(await accept(panel))
  expect(api.acceptHandoff).toHaveBeenCalledWith("hof-1", expect.objectContaining({ teamId: "team-web" }))
})

it("com conteúdo de um time, fica com a pessoa ou nele", async () => {
  api.listHandoffs.mockResolvedValue([handoff({ teams: ["", "team-web"] })])
  const { panel } = await open()
  await userEvent.click(await panel.findByLabelText("Quem vê"))
  expect((await screen.findAllByRole("option")).map((o) => o.textContent)).toEqual(["Só eu", "Time Web"])
  await userEvent.click(screen.getByRole("option", { name: "Time Web" }))
  await userEvent.click(await accept(panel))
  expect(api.acceptHandoff).toHaveBeenCalledWith("hof-1", expect.objectContaining({ teamId: "team-web" }))
})

it("de fora do time, fica só com a pessoa", async () => {
  api.listHandoffs.mockResolvedValue([handoff({ teams: [""] })])
  expect(await (await open([])).panel.findByText(/a sandbox fica só com você/)).toBeTruthy()
})

it("com a imagem impedida, diz o motivo e continua aberto; o campo avisa quais são", async () => {
  api.listBlueprints.mockResolvedValue([
    { id: "linux", name: "Linux", source: "builtin" },
    { id: "api", name: "API", source: "builtin", blocked: "A imagem foi impedida." },
  ])
  api.acceptHandoff.mockRejectedValue(
    new ApiError(409, "image_blocked", "A imagem deste blueprint foi impedida: 1 falha crítica.")
  )
  const { panel, onClose } = await open()
  expect(await panel.findByText(/Com a imagem impedida: API\./)).toBeTruthy()
  await userEvent.click(await accept(panel))
  expect(await panel.findByText("A imagem deste blueprint foi impedida: 1 falha crítica.")).toBeTruthy()
  expect(onClose).not.toHaveBeenCalled()
  expect(await accept(panel)).toBeEnabled()
})

it("um blueprint salvo avisa que o branch pode não ser usado; o do catálogo, não", async () => {
  api.listBlueprints.mockResolvedValue([
    { id: "linux", name: "Linux", source: "builtin" },
    { id: "salvo", name: "Outro", source: "snapshot", repo: "git.example.com/acme/outro" },
  ])
  const { panel } = await open()
  const pick = async (name: string) => {
    await userEvent.click(await panel.findByLabelText("Blueprint"))
    await userEvent.click(await screen.findByRole("option", { name }))
  }
  await pick("Linux")
  expect(panel.queryByText(/o branch pode não ser usado/)).toBeNull()
  await pick("Outro")
  expect(panel.getByText(/Se este blueprint já traz.*o branch pode não ser usado/)).toBeTruthy()
  await pick("Automático")
  expect(panel.queryByText(/o branch pode não ser usado/)).toBeNull()
})

it("o automático avisa quando pode escolher um blueprint salvo", async () => {
  api.listBlueprints.mockResolvedValue([
    { id: "linux", name: "Linux", source: "builtin" },
    { id: "salvo", name: "Loja", source: "snapshot", repo: "git.example.com/acme/loja" },
  ])
  const { panel } = await open()
  expect(await panel.findByText(/O automático pode usar um blueprint salvo/)).toBeTruthy()
})

it("sem conta de código, diz como conectar; repositório retirado bloqueia", async () => {
  api.matchConnection.mockResolvedValue(match({ connectionId: "", reason: "not_connected", candidates: [] }))
  const { panel } = await open()
  expect(await panel.findByText(/Você não tem conta de código neste servidor/)).toBeTruthy()
  expect(await accept(panel)).toBeEnabled()
})

it("o repositório que a organização não deixa bloqueia o aceite", async () => {
  api.matchConnection.mockResolvedValue(match({ blocked: "a organização não deixa trabalhar em loja" }))
  const { panel } = await open()
  expect(await panel.findByText(/organização não deixa trabalhar em loja\./)).toBeTruthy()
  expect(await accept(panel)).toBeDisabled()
})

it("no limite de ligadas, suspender uma segue com o aceite", async () => {
  const full = Object.assign(new ApiError(409, "running_limit", "limite"), {
    sandboxes: [{ id: "sbx-2", title: "Fila" }],
  })
  api.acceptHandoff.mockRejectedValueOnce(full)
  api.suspendSandbox.mockResolvedValue(undefined)
  const { panel, onClose } = await open()
  await userEvent.click(await accept(panel))
  await userEvent.click(await panel.findByRole("button", { name: "Suspender Fila e continuar" }))
  await waitFor(() => expect(onClose).toHaveBeenCalled())
  expect(api.acceptHandoff).toHaveBeenCalledTimes(2)
})

it("mostra a recusa e mantém a oferta aberta", async () => {
  api.acceptHandoff.mockRejectedValue(new ApiError(422, "validation_failed", "o blueprint não existe"))
  const { panel, onClose } = await open()
  await userEvent.click(await accept(panel))
  expect(await panel.findByText("o blueprint não existe.")).toBeTruthy()
  expect(onClose).not.toHaveBeenCalled()
})

it("a oferta que acaba com a tela aberta diz que não vale mais", async () => {
  api.acceptHandoff.mockRejectedValue(new ApiError(404, "not_found", "não encontrado"))
  const { panel } = await open()
  const button = await accept(panel)
  api.listHandoffs.mockResolvedValue([])
  await userEvent.click(button)
  expect(await panel.findByText(/Esta oferta não vale mais/)).toBeTruthy()
  expect(panel.queryByRole("button", { name: "Aceitar e criar sandbox" })).toBeNull()
})

it("recusa o trabalho", async () => {
  const { panel, onClose } = await open()
  await userEvent.click(await panel.findByRole("button", { name: "Recusar" }))
  expect(api.refuseHandoff).toHaveBeenCalledWith("hof-1")
  await waitFor(() => expect(onClose).toHaveBeenCalled())
})

it("a falha ao carregar dá para tentar de novo", async () => {
  api.listHandoffs.mockRejectedValueOnce(new Error("fora do ar"))
  const { panel } = await open()
  await userEvent.click(await panel.findByRole("button", { name: "Tentar de novo" }))
  expect(await accept(panel)).toBeTruthy()
})

it("a seção da barra some sem ofertas", async () => {
  const onSelect = vi.fn()
  const view = renderWithQuery(<ReceivedHandoffs now={new Date()} onSelect={onSelect} />)
  await userEvent.click(await screen.findByRole("button", { name: /Corrigir o login/ }))
  expect(onSelect).toHaveBeenCalledWith("hof-1")
  view.unmount()
  api.listHandoffs.mockResolvedValue([])
  const empty = renderWithQuery(<ReceivedHandoffs now={new Date()} onSelect={onSelect} />)
  await act(async () => {})
  expect(empty.container.textContent).toBe("")
})

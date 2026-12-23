import { screen, waitFor, within } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { beforeEach, expect, it, vi } from "vitest"

import type { BlueprintDetail, BlueprintRun, BlueprintUpkeep, BlueprintVersion } from "@/lib/api"
import { account, OWNER_CAN, PERSONAL_ACCOUNT, renderWithQuery } from "@/test/render"
import { BlueprintEditor } from "./blueprint-editor"

const { api, toast } = vi.hoisted(() => ({
  api: {
    getBlueprint: vi.fn(),
    updateBlueprint: vi.fn(),
    getUpkeep: vi.fn(),
    setUpkeep: vi.fn(),
    listRuns: vi.fn(),
    getRun: vi.fn(),
    startRun: vi.fn(),
    cancelRun: vi.fn(),
    listConnections: vi.fn(),
    listTeamConnections: vi.fn(),
    matchConnection: vi.fn(),
    searchRepositories: vi.fn(),
  },
  toast: { success: vi.fn(), error: vi.fn(), warning: vi.fn(), info: vi.fn() },
}))
vi.mock("@/lib/api", () => ({ api }))
vi.mock("sonner", () => ({ toast }))

const REPO = "https://gitlab.com/acme/api"
const files = { devcontainer: '{"name":"api"}', dockerfile: "" }
const version = (p: Partial<BlueprintVersion> = {}): BlueprintVersion => ({
  ...files,
  version: 7,
  status: "ready",
  author: "Ana",
  createdAt: "2026-12-20T10:00:00Z",
  ...p,
})
const detail = (p: Partial<BlueprintDetail> = {}): BlueprintDetail => ({
  ...files,
  id: "bp-api",
  name: "API",
  description: "",
  sessionInit: "",
  memoryMb: 2048,
  source: "snapshot",
  can: OWNER_CAN.blueprint,
  version: 7,
  latestVersion: 7,
  versions: [version()],
  editable: true,
  canBuild: true,
  baseImage: "ra/base",
  ...p,
})
const upkeep = (p: Partial<BlueprintUpkeep> = {}): BlueprintUpkeep => ({ test: true, checks: [], editable: true, ...p })
const run = (p: Partial<BlueprintRun> = {}): BlueprintRun => ({
  id: "run-1",
  kind: "test",
  reason: "edit",
  state: "failed",
  version: 8,
  error: "`npm test` terminou com o código 1",
  createdAt: "2026-12-20T10:00:00Z",
  finishedAt: "2026-12-20T10:05:00Z",
  ...p,
})
const rejected = () => detail({ latestVersion: 8, versions: [version({ version: 8, status: "rejected" }), version()] })
const mount = () => renderWithQuery(<BlueprintEditor id="bp-api" onClose={vi.fn()} onOpen={vi.fn()} />)

beforeEach(() => {
  vi.resetAllMocks()
  api.getBlueprint.mockResolvedValue(detail())
  api.getUpkeep.mockResolvedValue(upkeep())
  api.setUpkeep.mockImplementation(async (_id: string, req: Partial<BlueprintUpkeep>) => upkeep(req))
  api.listRuns.mockResolvedValue([])
  api.listConnections.mockResolvedValue([account(), PERSONAL_ACCOUNT])
  api.listTeamConnections.mockResolvedValue({ items: [] })
  api.searchRepositories.mockResolvedValue({ items: [], failed: [] })
  api.matchConnection.mockResolvedValue({
    connectionId: "con-trabalho",
    candidates: [account()],
    reason: "",
    blocked: "",
  })
})

it("liga o teste e diz o que ele confere", async () => {
  api.getUpkeep.mockResolvedValue(upkeep({ test: false }))
  mount()
  const test = await screen.findByRole("switch", { name: "Testar antes de publicar" })
  expect(test).not.toBeChecked()
  expect(screen.queryByRole("button", { name: "Testar agora" })).toBeNull()
  await userEvent.click(test)
  expect(api.setUpkeep).toHaveBeenCalledWith("bp-api", { test: true, repoUrl: "", branch: "" })
  expect(await screen.findByText(/O teste confere se a sandbox abre/)).toBeTruthy()
  expect(test).toBeChecked()
})

it("mostra os comandos na ordem e pede um teste agora", async () => {
  api.getUpkeep.mockResolvedValue(upkeep({ checks: ["npm ci", "npm test"] }))
  api.startRun.mockResolvedValue(run({ state: "waiting", finishedAt: undefined }))
  mount()
  expect((await screen.findByText("npm ci")).closest("ol")).toHaveTextContent("npm cinpm test")
  await userEvent.click(screen.getByRole("button", { name: "Testar agora" }))
  expect(api.startRun).toHaveBeenCalledWith("bp-api", "test")
  await waitFor(() => expect(toast.success).toHaveBeenCalledWith("Teste pedido", expect.anything()))
})

it("escolhe o repositório com a conta da pessoa, nunca com a do time", async () => {
  const robot = account({ id: "con-robo", name: "Robô", teamId: "team-web" })
  api.matchConnection.mockResolvedValue({
    connectionId: "con-robo",
    candidates: [robot, account(), PERSONAL_ACCOUNT],
    reason: "",
    blocked: "",
  })
  mount()
  await userEvent.type(await screen.findByLabelText("Repositório do teste (opcional)"), REPO)
  const save = screen.getByRole("button", { name: "Salvar repositório" })
  const choice = await screen.findByLabelText("Conta de código")
  expect(save).toBeDisabled()
  await userEvent.click(choice)
  expect(screen.queryByRole("option", { name: "Robô" })).toBeNull()
  await userEvent.click(await screen.findByRole("option", { name: "Pessoal" }))
  await userEvent.type(screen.getByLabelText("Branch (opcional)"), "dev")
  await waitFor(() => expect(save).toBeEnabled())
  await userEvent.click(save)
  await waitFor(() =>
    expect(api.setUpkeep).toHaveBeenCalledWith("bp-api", {
      test: true,
      repoUrl: REPO,
      branch: "dev",
      connectionId: "con-pessoal",
      assume: undefined,
    })
  )
})

it("não salva um endereço inválido ou impedido, e avisa quem não tem conta", async () => {
  mount()
  const repo = await screen.findByLabelText("Repositório do teste (opcional)")
  await userEvent.type(repo, "nada")
  expect(screen.getByText("URL inválida.")).toBeTruthy()
  expect(screen.getByRole("button", { name: "Salvar repositório" })).toBeDisabled()
  await userEvent.click(screen.getByRole("button", { name: "Cancelar" }))
  expect(repo).toHaveValue("")

  api.matchConnection.mockResolvedValue({
    connectionId: "",
    candidates: [],
    reason: "not_connected",
    blocked: "o time não libera",
  })
  await userEvent.type(repo, REPO)
  expect(await screen.findByText("o time não libera.")).toBeTruthy()
  expect(screen.getByText(/só consegue ler um repositório público/)).toBeTruthy()
  expect(screen.getByRole("button", { name: "Salvar repositório" })).toBeDisabled()
})

it("diz quem empresta a conta e deixa outra pessoa assumir", async () => {
  api.getUpkeep.mockResolvedValue(upkeep({ repoUrl: REPO, branch: "dev", responsible: { name: "Bia", me: false } }))
  mount()
  expect(await screen.findByText(/Mantido por Bia/)).toHaveTextContent("O teste lê gitlab.com/acme/api, em dev.")
  expect(screen.queryByLabelText("Repositório do teste (opcional)")).toBeNull()
  await userEvent.click(screen.getByRole("button", { name: "Assumir com a minha conta" }))
  const save = screen.getByRole("button", { name: "Assumir a manutenção" })
  await waitFor(() => expect(screen.getByLabelText("Conta de código")).toHaveTextContent("Trabalho"))
  await userEvent.click(save)
  await waitFor(() =>
    expect(api.setUpkeep).toHaveBeenCalledWith("bp-api", {
      test: true,
      repoUrl: REPO,
      branch: "dev",
      connectionId: "con-trabalho",
      assume: true,
    })
  )
})

it("acompanha o teste em curso e o cancela", async () => {
  api.getBlueprint.mockResolvedValue(
    detail({ latestVersion: 8, versions: [version({ version: 8, status: "testing" }), version()] })
  )
  api.listRuns.mockResolvedValue([run({ state: "waiting", error: undefined, finishedAt: undefined })])
  api.cancelRun.mockRejectedValueOnce(new Error("esta rodada já terminou"))
  mount()
  expect(await screen.findByText(/aguarda uma vaga/)).toHaveTextContent("A versão 7 continua valendo.")
  expect(screen.getByText("em teste")).toBeTruthy()
  expect(screen.getByRole("button", { name: "Salvar versão" })).toBeDisabled()
  expect(screen.getByRole("button", { name: "Testar agora" })).toBeDisabled()
  api.listRuns.mockResolvedValue([run({ state: "testing", error: undefined, finishedAt: undefined })])
  await userEvent.click(screen.getByRole("button", { name: "Cancelar a rodada da versão 8" }))
  expect(api.cancelRun).toHaveBeenCalledWith("bp-api", "run-1")
  await waitFor(() => expect(toast.error).toHaveBeenCalled())
  expect(await screen.findByText(/Testando a versão 8/)).toBeTruthy()
})

it("explica por que a versão não passou, mostra a saída e testa de novo", async () => {
  api.getBlueprint.mockResolvedValue(rejected())
  api.listRuns.mockResolvedValue([run()])
  api.getRun.mockResolvedValue(run({ log: "Error: Cannot find module" }))
  api.updateBlueprint.mockResolvedValue({ version: version({ version: 9, status: "testing" }), warnings: [] })
  mount()
  const alert = await screen.findByRole("alert")
  await waitFor(() =>
    expect(alert).toHaveTextContent(
      "A versão 8 não passou no teste: npm test terminou com o código 1.A versão 7 continua valendo."
    )
  )
  await userEvent.click(within(alert).getByRole("button", { name: "Ver a saída do teste da versão 8" }))
  expect(await screen.findByLabelText("Saída do teste da versão 8")).toHaveTextContent("Cannot find module")
  await userEvent.click(screen.getByRole("button", { name: "Testar de novo" }))
  expect(api.updateBlueprint).toHaveBeenCalledWith("bp-api", { ...files, baseVersion: 8 })
})

it("não trata o teste cancelado como falha", async () => {
  api.getBlueprint.mockResolvedValue(rejected())
  api.listRuns.mockResolvedValue([run({ state: "canceled", error: "cancelada por Ana" })])
  mount()
  expect(await screen.findByText(/O teste da versão 8 foi cancelado/)).toBeTruthy()
  expect(screen.getByText("Cancelada por Ana")).toBeTruthy()
  expect(screen.queryByRole("button", { name: /a saída/ })).toBeNull()
})

it("guarda as rodadas, com a saída só para quem edita", async () => {
  const done = run({ id: "run-2", state: "done", version: 0, error: undefined })
  api.listRuns.mockResolvedValue([done, run()])
  api.getRun.mockRejectedValueOnce(new Error("caiu")).mockResolvedValue(done)
  const { unmount } = mount()
  const row = (await screen.findByText("Passou no teste")).closest("li")!
  expect(row).toHaveTextContent("Versão original")
  await userEvent.click(within(row).getByRole("button", { name: /Ver a saída/ }))
  expect(await screen.findByText("Não foi possível carregar a saída do teste: caiu")).toBeTruthy()
  await userEvent.click(screen.getByRole("button", { name: "Tentar de novo" }))
  expect(await screen.findByText("Esta rodada não deixou saída.")).toBeTruthy()
  unmount()

  api.getBlueprint.mockResolvedValue(detail({ editable: false }))
  api.getUpkeep.mockResolvedValue(upkeep({ editable: false, responsible: { name: "Bia", me: false } }))
  mount()
  expect(await screen.findByText("Passou no teste")).toBeTruthy()
  expect(screen.getByRole("switch", { name: "Testar antes de publicar" })).toHaveAttribute("aria-disabled", "true")
  expect(screen.queryByRole("button", { name: /a saída|Testar agora|Assumir/ })).toBeNull()
})

it("some para quem só vê um blueprint sem manutenção, e avisa quando não carrega", async () => {
  api.getUpkeep.mockResolvedValue(upkeep({ test: false, editable: false }))
  const { unmount } = mount()
  await screen.findByLabelText("devcontainer.json")
  await waitFor(() => expect(screen.queryByRole("heading", { name: "Manutenção" })).toBeNull())
  unmount()

  api.getUpkeep.mockRejectedValue(new Error("fora do ar"))
  mount()
  expect(await screen.findByText("Não foi possível carregar a manutenção: fora do ar")).toBeTruthy()
})

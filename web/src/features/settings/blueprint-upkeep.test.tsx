import { screen, waitFor, within } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { beforeEach, describe, expect, it, vi } from "vitest"

import type { BlueprintDetail, BlueprintRun, BlueprintUpkeep, BlueprintVersion } from "@/lib/api"
import { account, OWNER_CAN, PERSONAL_ACCOUNT, renderWithQuery } from "@/test/render"
import { BlueprintEditor } from "./blueprint-editor"

const { api, toast } = vi.hoisted(() => ({
  api: {
    getBlueprint: vi.fn(),
    getBlueprintNetwork: vi.fn(),
    updateBlueprint: vi.fn(),
    getUpkeep: vi.fn(),
    getSavedWorkspace: vi.fn(),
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
const upkeep = (p: Partial<BlueprintUpkeep> = {}): BlueprintUpkeep => ({
  test: true,
  refresh: false,
  onFix: false,
  workspace: false,
  refreshable: false,
  saved: false,
  checks: [],
  editable: true,
  ...p,
})
/** O que vai no pedido quando ninguém mexeu na atualização automática. */
const KEPT = {
  test: true,
  refresh: false,
  onFix: false,
  workspace: false,
  cron: "0 3 * * 0",
  timeZone: Intl.DateTimeFormat().resolvedOptions().timeZone,
}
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
  api.getBlueprintNetwork.mockResolvedValue({
    restricted: false,
    granted: [],
    hosts: [],
    revision: 0,
    warnings: [],
    editable: true,
    available: ["pypi.org"],
  })
  api.getUpkeep.mockResolvedValue(upkeep())
  api.setUpkeep.mockImplementation(async (_id: string, req: Partial<BlueprintUpkeep>) => upkeep(req))
  api.getSavedWorkspace.mockResolvedValue({ bytes: 3e9, shared: false })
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
  expect(api.setUpkeep).toHaveBeenCalledWith("bp-api", { ...KEPT, repoUrl: "", branch: "" })
  expect(await screen.findByText(/O teste confere se a sandbox abre/)).toBeTruthy()
  expect(test).toBeChecked()
})

it("mostra os comandos na ordem e pede um teste agora", async () => {
  api.getUpkeep.mockResolvedValue(upkeep({ checks: ["npm ci", "npm test"] }))
  api.startRun.mockResolvedValue(run({ state: "waiting", finishedAt: undefined }))
  mount()
  expect((await screen.findByText("npm ci")).closest("ol")).toHaveTextContent("npm cinpm test")
  await userEvent.click(screen.getByRole("button", { name: "Testar agora" }))
  expect(api.startRun).toHaveBeenCalledWith("bp-api", "test", undefined)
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
      ...KEPT,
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
      ...KEPT,
      repoUrl: REPO,
      branch: "dev",
      connectionId: "con-trabalho",
      assume: true,
    })
  )
})

it("diz o que o teste espera, e que ele nunca abre com o limite de uma ligada", async () => {
  api.getBlueprint.mockResolvedValue(detail())
  api.getUpkeep.mockResolvedValue(upkeep({ test: true, noRoom: "team" }))
  const error = "o orçamento do time, que volta em 1º de janeiro"
  api.listRuns.mockResolvedValue([run({ state: "waiting", error, finishedAt: undefined })])
  mount()
  expect(
    await screen.findByText(/O teste da versão 8 aguarda o orçamento do time, que volta em 1º de janeiro\./)
  ).toBeVisible()
  expect(await screen.findByText(/o teste nunca abre: o time pode ter uma sandbox ligada/)).toBeVisible()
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

const withDocker = (p: Partial<BlueprintDetail> = {}) => {
  const dockerfile = "FROM ra/base"
  return detail({ dockerfile, versions: [version({ dockerfile })], ...p })
}
const refreshing = (p: Partial<BlueprintUpkeep> = {}) =>
  upkeep({
    refresh: true,
    refreshable: true,
    cron: "0 3 * * 0",
    timeZone: "UTC",
    nextRunAt: "2030-01-06T03:00:00Z",
    responsible: { name: "Ana", me: true },
    ...p,
  })
const AUTO = "Atualizar automaticamente"
const saved = (change: object) =>
  waitFor(() =>
    expect(api.setUpkeep).toHaveBeenLastCalledWith(
      "bp-api",
      expect.objectContaining({ test: true, refresh: true, cron: "0 3 * * 0", timeZone: "UTC", ...change })
    )
  )

it("só oferece a atualização a quem tem um Dockerfile em vigor", async () => {
  mount()
  expect(await screen.findByText("Este blueprint usa uma imagem pronta. Não há o que refazer.")).toBeTruthy()
  expect(screen.getByRole("switch", { name: AUTO })).toHaveAttribute("aria-disabled", "true")
  expect(screen.queryByRole("button", { name: "Atualizar agora" })).toBeNull()
})

it("liga a atualização, com o que ela usa à vista, e escolhe quando", async () => {
  api.getBlueprint.mockResolvedValue(withDocker())
  api.getUpkeep.mockResolvedValue(upkeep({ refreshable: true }))
  api.setUpkeep.mockImplementation(async (_id: string, req: Partial<BlueprintUpkeep>) =>
    refreshing({ ...req, timeZone: "UTC" })
  )
  mount()
  expect(await screen.findByText(/rodam com a sua conta e contam nos seus limites/)).toBeTruthy()
  await userEvent.click(screen.getByRole("switch", { name: AUTO }))
  expect(api.setUpkeep).toHaveBeenLastCalledWith("bp-api", { ...KEPT, refresh: true, repoUrl: "", branch: "" })
  expect(await screen.findByText(/A partir de:/)).toHaveTextContent("Uma manutenção roda por vez")

  await userEvent.click(screen.getByRole("switch", { name: /Atualizar também quando surgir uma correção/ }))
  await saved({ onFix: true })

  await userEvent.click(screen.getByLabelText("Quando"))
  expect(screen.queryByRole("option", { name: "A cada hora" })).toBeNull()
  await userEvent.click(await screen.findByRole("option", { name: "Todo dia" }))
  await userEvent.click(screen.getByRole("button", { name: "Salvar horário" }))
  await saved({ cron: "0 3 * * *" })
  await waitFor(() => expect(screen.queryByRole("button", { name: "Salvar horário" })).toBeNull())
})

it("desligar o teste desliga também a atualização, e desistir do horário o devolve", async () => {
  api.getBlueprint.mockResolvedValue(withDocker())
  api.getUpkeep.mockResolvedValue(refreshing())
  mount()
  const time = await screen.findByLabelText("Horário")
  await userEvent.clear(time)
  expect(screen.getByRole("button", { name: "Salvar horário" })).toBeDisabled()
  await userEvent.click(screen.getByRole("button", { name: "Cancelar" }))
  expect(time).toHaveValue("03:00")
  await userEvent.click(screen.getByRole("switch", { name: "Testar antes de publicar" }))
  await saved({ test: false, refresh: false })
})

it("diz por que parou, e só segue com um sim de quem empresta a conta", async () => {
  api.getBlueprint.mockResolvedValue(withDocker())
  const changed = { reason: "changed" as const, message: "outra pessoa mudou os arquivos" }
  // O editor mostra a última versão; quem confirma lê a que vale.
  const inForce = {
    version: 6,
    devcontainer: '{"name":"em vigor"}',
    dockerfile: "FROM ra/base\nRUN true",
    digest: "d6",
  }
  api.getUpkeep.mockResolvedValue(refreshing({ paused: changed, nextRunAt: undefined, inForce }))
  api.setUpkeep.mockResolvedValue(refreshing())
  const { unmount } = mount()
  expect(await screen.findByText("Pausada: outra pessoa mudou os arquivos.")).toBeTruthy()
  expect(screen.getByText(/eles vão rodar com a sua conta/)).toBeTruthy()
  expect(screen.getByLabelText("Dockerfile em vigor, versão 6")).toHaveValue(inForce.dockerfile)
  expect(screen.getByLabelText("devcontainer.json em vigor, versão 6")).toHaveValue(inForce.devcontainer)
  // Se eles mudaram depois da leitura, o servidor recusa, e a tela mostra os novos.
  api.setUpkeep.mockRejectedValueOnce(new Error("os arquivos em vigor não são os que você leu"))
  const newer = { ...inForce, version: 7, dockerfile: "FROM ra/base\nRUN false", digest: "d7" }
  api.getUpkeep.mockResolvedValue(refreshing({ paused: changed, nextRunAt: undefined, inForce: newer }))
  await userEvent.click(screen.getByRole("button", { name: "Confirmar e retomar" }))
  await saved({ assume: true, filesDigest: "d6" })
  expect(await screen.findByLabelText("Dockerfile em vigor, versão 7")).toHaveValue(newer.dockerfile)
  await userEvent.click(screen.getByRole("button", { name: "Confirmar e retomar" }))
  await saved({ assume: true, filesDigest: "d7" })
  await waitFor(() => expect(screen.queryByText(/Pausada/)).toBeNull())
  unmount()

  const account = { reason: "account" as const, message: "a conta de código do teste foi removida" }
  api.getUpkeep.mockResolvedValue(refreshing({ paused: account, nextRunAt: undefined }))
  const second = mount()
  expect(await screen.findByText(/Escolha outra conta de código/)).toBeTruthy()
  expect(screen.queryByRole("button", { name: /etomar/ })).toBeNull()
  second.unmount()

  const failures = { reason: "failures" as const, message: "3 atualizações seguidas falharam" }
  api.getUpkeep.mockResolvedValue(refreshing({ paused: failures, nextRunAt: undefined }))
  mount()
  expect(await screen.findByRole("button", { name: "Retomar com a minha conta" })).toBeTruthy()
  expect(screen.getByText(/Confira as últimas rodadas/)).toBeTruthy()
})

it("quem assume uma atualização parada lê o que ela usa antes de aceitar", async () => {
  api.getBlueprint.mockResolvedValue(withDocker())
  const paused = { reason: "person" as const, message: "a pessoa não pode mais manter este blueprint" }
  const inForce = { version: 7, devcontainer: "{}", dockerfile: "FROM ra/base", digest: "d7" }
  api.getUpkeep.mockResolvedValue(
    refreshing({ paused, nextRunAt: undefined, inForce, responsible: { name: "Bia", me: false } })
  )
  mount()
  const alert = (await screen.findByText(/^Pausada/)).closest<HTMLElement>("[role=alert]")!
  await userEvent.click(within(alert).getByRole("button", { name: "Assumir com a minha conta" }))
  expect(screen.getByText(/passam a rodar com a sua conta/)).toBeTruthy()
  expect(screen.queryByRole("button", { name: "Assumir com a minha conta" })).toBeNull()
  expect(screen.getByLabelText("Dockerfile em vigor, versão 7")).toHaveValue("FROM ra/base")
  await userEvent.click(screen.getByRole("button", { name: "Assumir a manutenção" }))
  await saved({ assume: true, filesDigest: "d7" })
})

it("não liga com a conta de outra pessoa", async () => {
  api.getBlueprint.mockResolvedValue(withDocker())
  api.getUpkeep.mockResolvedValue(upkeep({ refreshable: true, responsible: { name: "Bia", me: false } }))
  const { unmount } = mount()
  expect(await screen.findByText(/Para ligar, assuma a manutenção com a sua conta/)).toBeTruthy()
  expect(screen.getByRole("switch", { name: AUTO })).toHaveAttribute("aria-disabled", "true")
  unmount()

  api.getUpkeep.mockResolvedValue(refreshing({ editable: false, responsible: { name: "Bia", me: false } }))
  mount()
  expect(await screen.findByText("Toda semana, domingo às 03:00 (UTC).")).toBeTruthy()
  expect(screen.queryByLabelText("Quando")).toBeNull()
  expect(screen.queryByText(/com a sua conta/)).toBeNull()
})

it("a atualização em curso não impede uma edição nem pede para recarregar", async () => {
  api.getUpkeep.mockResolvedValue(refreshing())
  api.getBlueprint.mockResolvedValue(withDocker())
  api.startRun.mockResolvedValueOnce(run({ kind: "image" })).mockRejectedValueOnce(new Error("há uma em curso"))
  mount()
  const now = await screen.findByRole("button", { name: "Atualizar agora" })
  await waitFor(() => expect(now).toBeEnabled())
  const dockerfile = "FROM ra/base"
  const refreshed = version({ dockerfile, version: 8, status: "building", automatic: true, author: "Plataforma" })
  api.getBlueprint.mockResolvedValue(withDocker({ latestVersion: 8, versions: [refreshed, version({ dockerfile })] }))
  api.listRuns.mockResolvedValue([run({ kind: "image", state: "building", error: undefined, finishedAt: undefined })])
  await userEvent.click(now)
  expect(api.startRun).toHaveBeenCalledWith("bp-api", "image", undefined)
  const progress = await screen.findByText(/Atualização com os mesmos arquivos/)
  expect(progress).toHaveTextContent("A versão 7 continua valendo. Salvar uma edição a cancela.")
  expect(screen.getByRole("button", { name: "Cancelar a rodada da versão 8" })).toBeTruthy()
  expect(screen.queryByText(/Há uma versão mais nova/)).toBeNull()
  expect(screen.getByRole("button", { name: "Construir de novo" })).toBeEnabled()
})

it("conta no histórico o que cada atualização fez", async () => {
  const image = (p: Partial<BlueprintRun>) => run({ kind: "image", error: undefined, ...p })
  api.listRuns.mockResolvedValue([
    image({ id: "a", state: "done", reason: "schedule" }),
    image({ id: "b", state: "done", reason: "fix" }),
    image({ id: "c", state: "skipped", error: "há uma versão que ainda não vale" }),
    image({ id: "d", state: "canceled", error: "cancelada por uma edição" }),
  ])
  mount()
  expect(await screen.findByText("Atualizado")).toBeTruthy()
  expect(screen.getByText("Atualizado por uma correção de segurança")).toBeTruthy()
  expect(screen.getByText("Não atualizado: há uma versão que ainda não vale")).toBeTruthy()
  expect(screen.getByText("Cancelada por uma edição")).toBeTruthy()
})

it("relê a manutenção quando outra versão passa a valer", async () => {
  api.getUpkeep.mockResolvedValue(upkeep())
  api.updateBlueprint.mockResolvedValue({ version: version({ version: 8 }), warnings: [] })
  mount()
  expect(await screen.findByText(/usa uma imagem pronta/)).toBeTruthy()
  const dockerfile = "FROM ra/base"
  api.getBlueprint.mockResolvedValue(
    withDocker({ version: 8, latestVersion: 8, versions: [version({ version: 8, dockerfile }), version()] })
  )
  api.getUpkeep.mockResolvedValue(upkeep({ refreshable: true }))
  await userEvent.type(screen.getByLabelText("devcontainer.json"), " ")
  await userEvent.click(screen.getByRole("button", { name: "Salvar versão" }))
  await waitFor(() => expect(screen.getByRole("switch", { name: AUTO })).not.toHaveAttribute("aria-disabled", "true"))
})

it("mostra a quem salva o repositório que outra pessoa escolheu, e diz ao servidor qual viu", async () => {
  api.getBlueprint.mockResolvedValue(withDocker())
  api.getUpkeep.mockResolvedValue(upkeep({ repoUrl: REPO, refreshable: true, responsible: { name: "Bia", me: false } }))
  api.updateBlueprint.mockRejectedValue(new Error("o teste leria outro repositório"))
  api.startRun.mockRejectedValue(new Error("o teste leria outro repositório"))
  const { unmount } = mount()
  expect(await screen.findByText(/Ao salvar, o teste lê/)).toHaveTextContent(
    "Ao salvar, o teste lê gitlab.com/acme/api com a sua conta de código."
  )
  expect(screen.getByText(/Mantido por Bia/)).toHaveTextContent("o lê com a sua conta de código")
  await userEvent.click(screen.getByRole("button", { name: "Construir de novo" }))
  expect(api.updateBlueprint).toHaveBeenCalledWith("bp-api", expect.objectContaining({ testRepo: REPO }))
  const now = screen.getByRole("button", { name: "Atualizar agora" })
  await waitFor(() => expect(now).toBeEnabled())
  const reads = api.getUpkeep.mock.calls.length
  await userEvent.click(now)
  expect(api.startRun).toHaveBeenCalledWith("bp-api", "image", REPO)
  await waitFor(() => expect(api.getUpkeep.mock.calls.length).toBeGreaterThan(reads))
  unmount()

  api.getUpkeep.mockResolvedValue(upkeep({ repoUrl: REPO, responsible: { name: "Ana", me: true } }))
  mount()
  await screen.findByLabelText("Repositório do teste (opcional)")
  expect(screen.queryByText(/Ao salvar, o teste lê/)).toBeNull()
})

it("ao ligar, mostra os arquivos em vigor se o editor está com outros", async () => {
  const dockerfile = "FROM ra/base"
  const inForce = { version: 7, devcontainer: "{}", dockerfile, digest: "d7" }
  api.getBlueprint.mockResolvedValue(
    withDocker({ latestVersion: 8, versions: [version({ version: 8, dockerfile, status: "rejected" }), version()] })
  )
  api.getUpkeep.mockResolvedValue(upkeep({ refreshable: true, inForce }))
  mount()
  expect(await screen.findByText(/O editor mostra a versão 8, que não vale/)).toBeTruthy()
  expect(screen.getByLabelText("Dockerfile em vigor, versão 7")).toHaveValue(dockerfile)
  await userEvent.click(screen.getByRole("switch", { name: AUTO }))
  await saved({ filesDigest: "d7", cron: "0 3 * * 0", timeZone: expect.any(String) })
})

describe("workspace salvo", () => {
  const WORKSPACE = "Atualizar também o workspace salvo"
  const me = { name: "Ana", me: true }
  const original = { version: 0, devcontainer: "{}", dockerfile: "", digest: "d0" }
  const saved0 = (p: Partial<BlueprintUpkeep> = {}) =>
    upkeep({ saved: true, refreshable: true, inForce: original, repoUrl: REPO, responsible: me, ...p })

  it("sem Dockerfile, a atualização é a do workspace, com o disco e o que ele leva à vista", async () => {
    api.getUpkeep.mockResolvedValue(saved0())
    api.startRun.mockResolvedValue(run({ kind: "workspace" }))
    api.setUpkeep.mockImplementation(async (_id: string, req: Partial<BlueprintUpkeep>) => saved0(req))
    mount()
    expect(await screen.findByText(/O workspace tem 3 GB/)).toHaveTextContent("precisa do dobro disso livre")
    expect(screen.getByText(/Um commit não enviado ou um conflito/)).toBeTruthy()
    expect(screen.getByText(/com o workspace inteiro/)).toBeTruthy()
    await userEvent.click(screen.getByRole("switch", { name: AUTO }))
    expect(api.setUpkeep).toHaveBeenLastCalledWith(
      "bp-api",
      expect.objectContaining({ refresh: true, workspace: true, filesDigest: "d0" })
    )
    expect(screen.queryByRole("switch", { name: WORKSPACE })).toBeNull()
    await userEvent.click(screen.getByRole("button", { name: "Atualizar agora" }))
    expect(api.startRun).toHaveBeenCalledWith("bp-api", "workspace", REPO)
  })

  it("sem o repositório, diz o que falta para ligar", async () => {
    api.getUpkeep.mockResolvedValue(saved0({ repoUrl: "", responsible: undefined }))
    mount()
    expect(await screen.findByText(/escolha acima o repositório de onde ele veio/)).toBeTruthy()
    expect(screen.getByRole("switch", { name: AUTO })).toHaveAttribute("aria-disabled", "true")
    expect(screen.queryByRole("button", { name: "Atualizar agora" })).toBeNull()
    expect(api.getSavedWorkspace).not.toHaveBeenCalled()
  })

  it("ligada só para a imagem, e sem Dockerfile, pede a confirmação do workspace", async () => {
    const paused = { reason: "workspace" as const, message: "falta confirmar" }
    const waiting = (p: Partial<BlueprintUpkeep> = {}) => refreshing({ ...saved0(), refresh: true, paused, ...p })
    api.getUpkeep.mockResolvedValue(waiting())
    const first = mount()
    expect(await screen.findByText("Pausada: falta confirmar.")).toBeTruthy()
    expect(screen.getByText(/o workspace salvo passa a receber o código novo/)).toBeTruthy()
    await userEvent.click(screen.getByRole("button", { name: "Confirmar e retomar" }))
    await saved({ assume: true, workspace: true, filesDigest: "d0" })
    first.unmount()

    api.getUpkeep.mockResolvedValue(waiting({ repoUrl: "" }))
    const second = mount()
    expect(await screen.findByText(/Escolha acima o repositório de onde o workspace veio/)).toBeTruthy()
    expect(screen.queryByRole("button", { name: "Confirmar e retomar" })).toBeNull()
    second.unmount()

    api.getUpkeep.mockResolvedValue(waiting({ responsible: { name: "Bia", me: false } }))
    mount()
    const alert = (await screen.findByText(/^Pausada/)).closest<HTMLElement>("[role=alert]")!
    await userEvent.click(within(alert).getByRole("button", { name: "Assumir com a minha conta" }))
    await userEvent.click(screen.getByRole("button", { name: "Assumir a manutenção" }))
    await saved({ assume: true, workspace: true })
  })

  it("com Dockerfile, o workspace é uma escolha à parte", async () => {
    const inForce = { ...original, version: 7, dockerfile: "FROM ra/base" }
    const both = (p: Partial<BlueprintUpkeep> = {}) => refreshing({ ...saved0({ inForce }), refresh: true, ...p })
    api.getBlueprint.mockResolvedValue(withDocker())
    api.getSavedWorkspace.mockResolvedValue({ bytes: 3e9, shared: true })
    api.getUpkeep.mockResolvedValue(both())
    const first = mount()
    expect(await screen.findByText(/divide o disco com a atual/)).toBeTruthy()
    await userEvent.click(screen.getByRole("switch", { name: WORKSPACE }))
    await saved({ workspace: true })
    first.unmount()

    api.getUpkeep.mockResolvedValue(both({ repoUrl: "" }))
    const second = mount()
    expect(await screen.findByRole("switch", { name: WORKSPACE })).toHaveAttribute("aria-disabled", "true")
    expect(screen.getByText(/escolha acima o repositório/)).toBeTruthy()
    second.unmount()

    api.getUpkeep.mockResolvedValue(both({ responsible: { name: "Bia", me: false } }))
    api.getSavedWorkspace.mockRejectedValue(new Error("fora do ar"))
    mount()
    expect(await screen.findByRole("switch", { name: WORKSPACE })).toHaveAttribute("aria-disabled", "true")
    expect(screen.getByText(/assuma a manutenção/)).toBeTruthy()
    expect(await screen.findByText("Não foi possível medir o workspace.")).toBeTruthy()
  })

  it("acompanha a rodada até o workspace ficar salvo", async () => {
    api.getUpkeep.mockResolvedValue(saved0())
    api.getBlueprint.mockResolvedValue(
      detail({ latestVersion: 8, versions: [version({ version: 8, status: "testing" }), version()] })
    )
    api.listRuns.mockResolvedValue([
      run({ id: "run-2", kind: "workspace", state: "saving", error: undefined, finishedAt: undefined }),
      run({ kind: "workspace", state: "done", version: 7, error: undefined, commit: "0123456789abcdef" }),
    ])
    mount()
    expect(await screen.findByText(/passou no teste. Salvando o workspace/)).toHaveTextContent(
      "A versão 7 continua valendo."
    )
    expect(screen.getByRole("button", { name: "Cancelar a rodada da versão 8" })).toBeTruthy()
    expect(screen.getByText("01234567").parentElement).toHaveTextContent("Workspace atualizado no commit 01234567")
  })
})

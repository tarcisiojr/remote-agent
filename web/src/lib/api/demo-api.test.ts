import { describe, expect, it, vi } from "vitest"

import { ALL_REPOS } from "../repo-rule"
import { createDemoApi, DEMO_TEST_MS } from "./demo-api"
import { ApiError } from "./types"

const fixedNow = () => Date.parse("2026-12-19T12:00:00Z")

describe("createDemoApi", () => {
  it("começa com duas sandboxes ligadas, uma suspensa, uma sem ambiente, a de uma colega e quatro sessões", async () => {
    const api = createDemoApi({ now: fixedNow, activityRate: 0 })
    const list = await api.listSandboxes()
    expect(list.map((s) => s.id)).toEqual(["sbx-api", "sbx-web", "sbx-antiga", "sbx-importacao", "sbx-relatorio"])
    expect(list.flatMap((s) => s.sessions ?? []).length).toBe(4)
  })

  it("recria o ambiente da sandbox que o perdeu", async () => {
    const api = createDemoApi({ now: fixedNow, activityRate: 0 })
    const lost = async () => (await api.listSandboxes()).find((s) => s.id === "sbx-importacao")
    expect(await lost()).toMatchObject({ state: "failed", loss: "container" })
    await api.resumeSandbox("sbx-importacao")
    const back = await lost()
    expect(back).toMatchObject({ state: "running", lastError: expect.stringContaining("recriado") })
    expect(back?.loss).toBeUndefined()
  })

  it("simula nova saída nas sessões ativas", async () => {
    let t = fixedNow()
    const api = createDemoApi({ now: () => t, activityRate: 1, random: () => 0 })
    const before = (await api.listSandboxes())[0].sessions![0]
    t += 5000
    const after = (await api.listSandboxes())[0].sessions![0]
    expect(after.lastActivity).not.toBe(before.lastActivity)
  })

  it("cria, recusa nome repetido e encerra sessões", async () => {
    const api = createDemoApi({ now: fixedNow, activityRate: 0 })
    await expect(api.createSession("sbx-api")).resolves.toEqual({ name: "s3" })
    await expect(api.createSession("sbx-api", "fix-auth")).rejects.toBeInstanceOf(ApiError)
    await api.killSession("sbx-api", "s3")
    const names = (await api.listSandboxes())[0].sessions!.map((s) => s.name)
    expect(names).toEqual(["fix-auth", "testes"])
  })

  it("simula anexos e recusa sandbox desconhecida", async () => {
    const api = createDemoApi({ now: fixedNow })
    await expect(api.uploadAttachment("sbx-api", new File(["x"], "a.png"), "s1")).resolves.toEqual({
      path: "/home/dev/.remote-agents/anexos/a.png",
    })
    await expect(api.killSession("nao-existe", "x")).rejects.toMatchObject({ code: "not_found" })
  })
})

describe("ciclo de vida na demonstração", () => {
  it("cria, assenta, suspende, retoma e apaga sandboxes", async () => {
    const api = createDemoApi({ now: fixedNow, activityRate: 0 })
    await expect(api.me()).resolves.toMatchObject({ role: "admin" })
    await expect(api.logout()).resolves.toEqual({ logoutUrl: "" })
    expect((await api.listBlueprints()).length).toBe(3)
    await expect(api.createSandbox({ blueprint: "nao-existe" })).rejects.toMatchObject({ status: 400 })

    const created = await api.createSandbox({ blueprint: "linux-claude", repoUrl: "https://gitlab.com/a/b" })
    expect(created).toMatchObject({ state: "provisioning", connected: false })
    const listed = (await api.listSandboxes()).find((s) => s.id === created.id)
    expect(listed).toMatchObject({ state: "running", connected: true })

    await expect(api.suspendSandbox(created.id)).resolves.toMatchObject({ state: "suspending" })
    await expect(api.suspendSandbox(created.id)).rejects.toMatchObject({ code: "invalid_state" })
    await api.listSandboxes()
    await expect(api.resumeSandbox(created.id)).resolves.toMatchObject({ state: "resuming" })
    await api.deleteSandbox(created.id)
    expect((await api.listSandboxes()).some((s) => s.id === created.id)).toBe(false)
  })
})

describe("temas na demonstração", () => {
  it("instala, ativa e só apaga o que não está ativo", async () => {
    const api = createDemoApi({ now: fixedNow, activityRate: 0 })
    await expect(api.installTheme("{")).rejects.toMatchObject({ code: "invalid_theme" })
    await api.installTheme("{}")
    const { theme } = await api.installTheme('{"name":"acme","title":"ACME","version":"1"}')
    await api.activateTheme(theme.id)
    await expect(api.getProductName()).resolves.toBe("")
    await expect(api.deleteTheme(theme.id)).rejects.toMatchObject({ status: 409 })
    await api.activateTheme(null)
    await api.deleteTheme(theme.id)
    await expect(api.listThemes()).resolves.toHaveLength(1)
    expect(api.themeCssUrl(null)).toContain("data:")
    expect((await api.listAudit()).items).not.toHaveLength(0)
  })
})

describe("blueprints salvos na demonstração", () => {
  it("salva, usa e só apaga quando ninguém depende dele", async () => {
    const api = createDemoApi({ now: fixedNow, activityRate: 0 })
    const saved = await api.saveBlueprint("sbx-api", { name: "API pronta", description: "" })
    expect(saved).toMatchObject({ source: "snapshot", sessionInit: "claude" })
    const sbx = await api.createSandbox({ blueprint: saved.id })
    await expect(api.deleteBlueprint(saved.id)).rejects.toMatchObject({ status: 409 })
    await api.deleteSandbox(sbx.id)
    await api.deleteBlueprint(saved.id)
    await expect(api.deleteBlueprint("linux-claude")).rejects.toMatchObject({ status: 409 })
    await expect(api.deleteBlueprint(saved.id)).rejects.toMatchObject({ status: 404 })
  })
})

describe("edição de blueprints na demonstração", () => {
  it("salva versões, recusa edição antiga e restaura", async () => {
    const api = createDemoApi({ now: fixedNow })
    const copy = await api.duplicateBlueprint("linux-claude")
    const req = { devcontainer: '{"name": "Novo"}', dockerfile: "", baseVersion: 0 }
    await expect(api.updateBlueprint(copy.id, req)).resolves.toMatchObject({ version: { version: 1 }, warnings: [] })
    await expect(api.updateBlueprint(copy.id, req)).rejects.toMatchObject({ status: 409 })
    await expect(api.getBlueprint(copy.id)).resolves.toMatchObject({ latestVersion: 1, devcontainer: req.devcontainer })
    await api.restoreBlueprint(copy.id)
    await expect(api.getBlueprint(copy.id)).resolves.toMatchObject({ latestVersion: 0, versions: [] })
    await expect(api.getBlueprint("nada")).rejects.toMatchObject({ status: 404 })
  })

  it("testa cada versão, e a que falha não vale", async () => {
    let at = fixedNow()
    const api = createDemoApi({ now: () => at })
    const { id } = await api.duplicateBlueprint("linux-claude")
    const upkeep = { test: true, refresh: false, cron: "", timeZone: "UTC", onFix: false, workspace: false, branch: "" }
    await expect(api.getUpkeep(id)).resolves.toMatchObject({ test: false, checks: [], editable: true })
    expect((await api.setUpkeep(id, { ...upkeep, repoUrl: "" })).responsible).toBeUndefined()
    const repoUrl = "https://gitlab.com/empresa/api"
    const kept = await api.setUpkeep(id, { ...upkeep, repoUrl })
    expect(kept).toMatchObject({ repoUrl, responsible: { me: true } })

    const save = async (check: string, baseVersion: number) => {
      const devcontainer = JSON.stringify({ customizations: { "remote-agents": { checks: [check] } } })
      const { version } = await api.updateBlueprint(id, { devcontainer, dockerfile: "", baseVersion })
      expect(version.status).toBe("testing")
      return (await api.listRuns(id))[0]
    }
    await save("npm test", 0)
    at += DEMO_TEST_MS
    await expect(api.getBlueprint(id)).resolves.toMatchObject({ version: 1 })
    await expect(api.getUpkeep(id)).resolves.toMatchObject({ checks: ["npm test"] })

    const failed = await save("false", 1)
    at += DEMO_TEST_MS
    expect((await api.listBlueprints()).find((b) => b.id === id)).toMatchObject({ attention: "rejected" })
    await expect(api.getBlueprint(id)).resolves.toMatchObject({ version: 1, latestVersion: 2 })
    expect((await api.listRuns(id))[0]).toMatchObject({ id: failed.id, state: "failed", log: undefined })
    await expect(api.getRun(id, failed.id)).resolves.toMatchObject({ log: expect.any(String) })
    await expect(api.cancelRun(id, failed.id)).rejects.toMatchObject({ status: 409 })

    const canceled = await save("npm test", 2)
    await api.cancelRun(id, canceled.id)
    expect((await api.getBlueprint(id)).versions[0].status).toBe("rejected")
    await expect(api.startRun(id, "test")).resolves.toMatchObject({ version: 1, reason: "manual" })
    await expect(api.getRun(id, "nada")).rejects.toMatchObject({ status: 404 })
  })

  it("refaz a imagem, e uma edição passa na frente", async () => {
    const api = createDemoApi({ now: fixedNow })
    const id = "snap-demoapi"
    const { cron = "", timeZone = "", ...before } = await api.getUpkeep(id)
    expect(before).toMatchObject({ refresh: true, refreshable: true })
    const latest = (await api.getBlueprint(id)).latestVersion
    await expect(api.startRun(id, "image")).resolves.toMatchObject({ kind: "image", version: latest + 1 })
    const { versions, dockerfile } = await api.getBlueprint(id)
    expect(versions[0]).toMatchObject({ automatic: true, author: "Plataforma", status: "testing" })
    await api.updateBlueprint(id, { devcontainer: "{}", dockerfile, baseVersion: latest + 1 })
    const [edit, refresh] = await api.listRuns(id)
    expect([edit.state, refresh.state, refresh.error]).toEqual(["testing", "canceled", "cancelada por uma edição"])

    const request = { test: true, cron, timeZone, onFix: true, workspace: false, repoUrl: "", branch: "" }
    const off = await api.setUpkeep(id, { ...request, refresh: false })
    expect(off).toMatchObject({ refresh: false, onFix: false, cron, nextRunAt: undefined })
    await expect(api.setUpkeep("bp-demosite", { ...request, refresh: true })).rejects.toMatchObject({ status: 422 })
  })

  it("atualiza o workspace de um blueprint salvo sem Dockerfile", async () => {
    let at = fixedNow()
    const api = createDemoApi({ now: () => at })
    const id = "snap-demoapi"
    await api.restoreBlueprint(id)
    await expect(api.getUpkeep(id)).resolves.toMatchObject({
      saved: true,
      refreshable: true,
      inForce: { version: 0, dockerfile: "" },
    })
    await expect(api.getSavedWorkspace(id)).resolves.toMatchObject({ bytes: expect.any(Number) })
    await expect(api.getSavedWorkspace("bp-demosite")).rejects.toMatchObject({ status: 404 })
    const request = { test: true, refresh: true, cron: "0 3 * * 0", timeZone: "UTC", onFix: false, workspace: true }
    await expect(api.setUpkeep(id, { ...request, repoUrl: "", branch: "" })).rejects.toMatchObject({ status: 400 })
    const repoUrl = "https://gitlab.com/empresa/api"
    await expect(api.setUpkeep(id, { ...request, repoUrl, branch: "" })).resolves.toMatchObject({ workspace: true })
    await expect(api.startRun(id, "workspace")).resolves.toMatchObject({ kind: "workspace", version: 1 })
    at += DEMO_TEST_MS
    await expect(api.getBlueprint(id)).resolves.toMatchObject({ version: 1 })
  })
})

describe("propostas do agente na demonstração", () => {
  it("aprova ou recusa uma única vez", async () => {
    const api = createDemoApi({ now: fixedNow })
    const [proposal] = await api.listProposals()
    await expect(api.approveProposal(proposal.id)).resolves.toMatchObject({ name: proposal.name, source: "snapshot" })
    await expect(api.listProposals()).resolves.toEqual([])
    await expect(api.rejectProposal(proposal.id)).rejects.toMatchObject({ status: 404 })
  })
})

describe("contas de código na demonstração", () => {
  const repo = "https://gitlab.com/acme/api"

  it("conecta, escolhe pelo repositório, troca e apaga", async () => {
    const api = createDemoApi({ now: fixedNow })
    expect((await api.getConnectionOptions()).items).toHaveLength(2)
    await expect(api.matchConnection(repo)).resolves.toMatchObject({ reason: "not_connected" })
    await expect(
      api.createConnection({ provider: "gitlab", token: "ruim", repositories: ALL_REPOS })
    ).rejects.toMatchObject({ status: 422 })
    await expect(
      api.createConnection({ provider: "github", token: "ruim", repositories: ALL_REPOS })
    ).rejects.toMatchObject({ status: 422 })
    const first = await api.createConnection({ provider: "gitlab", token: "glpat-x", repositories: ALL_REPOS })
    expect(first).toMatchObject({ name: "dev-demonstracao em gitlab.com", default: true })
    const second = await api.createConnection({
      provider: "gitlab",
      token: "glpat-y",
      repositories: ALL_REPOS,
      name: "Acme",
      scopes: ["acme"],
    })
    await expect(api.matchConnection(repo)).resolves.toMatchObject({ connectionId: second.id })
    await expect(api.matchConnection("https://gitlab.com/outro/x")).resolves.toMatchObject({ connectionId: first.id })
    await expect(api.getConnectionPermissions(first.id)).resolves.toMatchObject({ kind: "pessoal" })
    const hub = await api.createConnection({
      repositories: ALL_REPOS,
      provider: "github",
      token: "github_pat_x",
      baseUrl: "https://git.example.com",
    })
    await expect(api.getConnectionPermissions(hub.id)).resolves.toMatchObject({ kind: "fine-grained" })

    await api.setSandboxConnection("sbx-api", second.id)
    await expect(api.getConnectionUsage(second.id)).resolves.toMatchObject({ sandboxes: [{ id: "sbx-api" }] })
    const moved = { baseUrl: "https://git.example.com", token: "glpat-z" }
    await expect(api.updateConnection(second.id, moved)).rejects.toMatchObject({ code: "identity_change" })
    await api.updateConnection(second.id, { default: true, scopes: [] })
    await expect(api.matchConnection(repo)).resolves.toMatchObject({ connectionId: second.id })
    await api.deleteConnection(second.id)
    await expect(api.deleteConnection(second.id)).rejects.toMatchObject({ status: 404 })
    await expect(api.listConnections()).resolves.toHaveLength(2)
  })

  it("conecta pela aplicação do servidor e volta à própria página", async () => {
    const api = createDemoApi()
    const input = { provider: "github", clientId: "Iv1", clientSecret: "s", slug: "acme" } as const
    const app = await api.createCodeApp(input)
    expect(app.installUrl).toContain("/apps/acme/")
    await expect(api.createCodeApp(input)).rejects.toMatchObject({ status: 409 })
    const { url } = await api.startAuthorization({ appId: app.id, repositories: ALL_REPOS })
    const id = new URLSearchParams(url).get("connection")!
    const { connection } = await api.confirmAuthorization(id)
    expect(connection).toMatchObject({ auth: "oauth", provider: "github" })
    expect((await api.listCodeApps()).items).toMatchObject([{ accounts: 1 }])
    await expect(api.startAuthorization({ connectionId: connection!.id })).resolves.toHaveProperty("url")
    await expect(api.getAuthorization("nada")).rejects.toMatchObject({ status: 410 })
    await api.cancelAuthorization(id)

    await expect(api.updateCodeApp(app.id, { slug: "" })).resolves.toMatchObject({ slug: "" })
    await expect(api.updateCodeApp("outra", {})).rejects.toMatchObject({ status: 404 })
    await api.deleteCodeApp(app.id)
    await expect(api.listConnections()).resolves.toMatchObject([{ reconnect: "app_gone" }])
    await expect(api.startAuthorization({ connectionId: connection!.id })).rejects.toMatchObject({ status: 422 })
    await expect(api.deleteConnection(connection!.id)).resolves.toEqual({ revocation: "failed" })
  })

  it("não aceita token pessoal quando a organização proíbe", async () => {
    const api = createDemoApi()
    const { name, policy } = await api.getOrganization()
    await api.setOrganization({ name, policy: { ...policy, personalTokensOff: true } })
    await expect(
      api.createConnection({ provider: "gitlab", token: "glpat-x", repositories: ALL_REPOS })
    ).rejects.toMatchObject({ code: "personal_tokens_off" })
  })

  it("as listas param o que fica de fora, sem apagar nada", async () => {
    const api = createDemoApi({ now: fixedNow })
    const only = (...entries: string[]) => ({ all: false, only: entries })
    const used = "https://gitlab.com/empresa/api"
    const conn = await api.createConnection({ provider: "gitlab", token: "glpat-x", repositories: only() })
    const request = { blueprint: "auto", repoUrl: used }
    await expect(api.matchConnection(used)).resolves.toMatchObject({
      connectionId: "",
      reason: "repository_not_allowed",
      blocked: expect.stringContaining("a conta de código não está liberada"),
    })
    await expect(api.createSandbox(request)).rejects.toMatchObject({ code: "repository_not_allowed" })
    await api.updateConnection(conn.id, { repositories: { ...ALL_REPOS, previous: only() } })
    await api.createTrigger(request)
    await api.saveSchedule(null, { ...request, teamId: "" } as never)
    expect((await api.getConnectionImpact(conn.id, only("gitlab.com/outro"))).triggers).toHaveLength(2)

    await expect(api.getOrganizationReposImpact(only())).resolves.toEqual({ sandboxes: 5, triggers: 1, schedules: 1 })
    await api.setOrganizationRepos({ ...only("gitlab.com/empresa/web"), previous: ALL_REPOS })
    await expect(api.setOrganizationRepos({ ...ALL_REPOS, previous: ALL_REPOS })).rejects.toMatchObject({ status: 409 })
    expect((await api.listTriggers())[0].blocked).toMatch(/^a organização/)
    expect((await api.listSchedules())[0].blocked).toMatch(/^a organização/)
    expect(await api.listSandboxes()).toHaveLength(5)
    await api.setOrganizationRepos({ ...ALL_REPOS, previous: only("gitlab.com/empresa/web") })

    await expect(api.getTeamReposImpact("team-pagamentos", only())).resolves.toMatchObject({ sandboxes: 2 })
    await api.setTeamRepos("team-pagamentos", { ...only("gitlab.com/empresa/web"), previous: ALL_REPOS })
    await expect(api.getTeamRepos("team-pagamentos")).resolves.toEqual(only("gitlab.com/empresa/web"))
    await expect(api.matchConnection(used, { teamId: "team-pagamentos" })).resolves.toMatchObject({
      blocked: expect.stringMatching(/^o time/),
    })
    await expect(api.matchConnection(used)).resolves.toMatchObject({ blocked: "" })
  })

  it("procura repositórios em partes", async () => {
    const api = createDemoApi({ now: fixedNow })
    const { id } = await api.createConnection({ provider: "gitlab", token: "glpat-x", repositories: ALL_REPOS })
    const first = await api.searchRepositories(id, { term: "servico-", page: 1 })
    expect(first).toMatchObject({
      nextPage: 2,
      items: expect.arrayContaining([expect.objectContaining({ allowed: true })]),
    })
    expect((await api.searchRepositories(id, { term: "servico-", page: 2 })).nextPage).toBeNull()
  })

  it("recusa criar quando falta escolher a conta", async () => {
    const api = createDemoApi({ now: fixedNow })
    const first = await api.createConnection({ provider: "gitlab", token: "glpat-x", repositories: ALL_REPOS })
    await api.createConnection({ provider: "gitlab", token: "glpat-y", repositories: ALL_REPOS })
    await api.updateConnection(first.id, { default: false })
    const req = { blueprint: "linux-claude", repoUrl: repo }
    await expect(api.createSandbox(req)).rejects.toMatchObject({ code: "connection_ambiguous" })
    await expect(api.createSandbox({ ...req, connectionId: first.id })).resolves.toMatchObject({
      connectionId: first.id,
    })
  })
})

describe("configurações na demonstração", () => {
  it("simula o quadro do gatilho", async () => {
    const api = createDemoApi({ now: fixedNow })
    const { id } = await api.createTrigger({ repoUrl: "https://github.com/a/b", blueprint: "linux-claude" })
    const [board] = await api.listBoards(id)
    const req = { boardId: board.id, stages: { ...board.suggested, failed: "" } }
    await expect(api.checkFlow(id, req)).resolves.toMatchObject({ problems: [], polled: true })
    await expect(api.setFlow(id, { ...req, boardId: "x" })).rejects.toMatchObject({ status: 422 })
    const { flow } = await api.setFlow(id, req)
    expect(flow).toMatchObject({ boardName: board.name, stages: { queue: { name: "Fila" } }, anyMover: false })
    expect(flow?.stages.failed).toBeUndefined()
    expect((await api.clearFlow(id)).flow).toBeNull()
    await expect(api.listBoards("x")).rejects.toMatchObject({ status: 404 })
  })

  it("simula segredos, gatilhos, tarefas e MR", async () => {
    const api = createDemoApi({ now: fixedNow })
    await expect(api.putSecret("minusculo", "x")).rejects.toMatchObject({ status: 400 })
    await api.putSecret("API_KEY", "x")
    await expect(api.listSecrets()).resolves.toEqual(["API_KEY", "NPM_TOKEN"])
    await api.deleteSecret("API_KEY")

    const trigger = await api.createTrigger({ repoUrl: "https://gitlab.com/a/b", blueprint: "linux-claude" })
    expect(trigger.secret).toBeTruthy()
    expect((await api.getTriggerWebhook(trigger.id)).secret).toBe(trigger.secret)
    const tool = await api.createTrigger({ source: "grafana", name: "Alertas", repoUrl: "", blueprint: "linux-claude" })
    expect(tool).toMatchObject({ provider: "grafana", name: "Alertas", label: "" })
    await api.deleteTrigger(tool.id)
    await expect(api.getTriggerWebhook("x")).rejects.toMatchObject({ status: 404 })
    const listed = await api.listTriggers()
    expect(listed).toHaveLength(1)
    expect(listed[0].secret).toBeUndefined()
    await api.updateTrigger(trigger.id, { instructions: "Só analise." })
    expect((await api.listTriggers())[0].instructions).toBe("Só analise.")
    await expect(api.updateTrigger("x", {})).rejects.toMatchObject({ status: 404 })

    const note = await api.createMemory({
      title: "T",
      summary: "S",
      content: "C",
      repoUrl: "https://gitlab.com/a/b.git",
    })
    expect(note).toMatchObject({ repo: "gitlab.com/a/b", byAgent: false })
    await api.updateMemory(note.id, { title: "T2", summary: "S", content: "C2" })
    await expect(api.getMemory(note.id)).resolves.toMatchObject({ title: "T2", content: "C2" })
    await api.setMemoryEnabled(false)
    await api.deleteMemory(note.id)
    const memory = await api.listMemories()
    expect(memory.enabled).toBe(false)
    expect(memory.items.map((m) => m.content)).toEqual([undefined])
    await expect(api.getMemory(note.id)).rejects.toMatchObject({ status: 404 })
    await api.deleteTrigger(trigger.id)
    await api.deleteTrigger("nao-existe")
    expect(await api.listTriggers()).toHaveLength(0)

    expect((await api.listTasks()).items.length).toBeGreaterThan(0)
    await expect(
      api.createMergeRequest("sbx-api", { sourceBranch: "a", targetBranch: "main", title: "t", description: "" })
    ).resolves.toEqual({ iid: 42, webUrl: "https://gitlab.com/empresa/api/-/merge_requests/42" })
    await expect(
      api.createMergeRequest("sbx-web", { sourceBranch: "a", targetBranch: "main", title: "t", description: "" })
    ).resolves.toEqual({ iid: 42, webUrl: "https://github.com/empresa/web/pull/42" })
  })
})

it("administra pessoas e provedores de login", async () => {
  const api = createDemoApi()
  const { person, password } = await api.createPerson({ name: "Bia", email: "bia@x.com", role: "dev" })
  expect(password).not.toBe("")
  await api.setPersonAccess(person.id, { role: "admin", disabled: true })
  await expect(api.resetPersonPassword(person.id)).resolves.toHaveProperty("password")
  await expect(api.resetPersonPassword("nada")).rejects.toMatchObject({ status: 404 })

  const input = {
    name: "Google",
    kind: "google" as const,
    issuerUrl: "",
    clientId: "c",
    allowed: ["x.com"],
    adminRole: "",
    requireAcr: [],
    requireAmr: [],
  }
  const google = await api.saveLoginProvider(null, { ...input, enabled: true, clientSecret: "s" })
  await expect(api.getLoginOptions()).resolves.toMatchObject({ providers: [{ name: "Google" }] })
  await api.saveLoginProvider(google.id, { ...input, enabled: false })
  await expect(api.getLoginOptions()).resolves.toMatchObject({ providers: [] })
  await api.setLocalLogin(false)
  await api.loginWithPassword("bia@x.com", "x")
  await api.changePassword("x", "y")
  const access = await api.getAccess()
  expect(access).toMatchObject({ local: false, providers: [{ enabled: false }] })
  expect(access.people.at(-1)).toMatchObject({ role: "admin", disabled: true, origin: "local" })
  await api.deleteLoginProvider(google.id)
  expect((await api.getAccess()).providers).toEqual([])
})

it("ajusta e restaura os tempos e limites", async () => {
  const api = createDemoApi()
  const agents = await api.listAgents()
  expect(agents.map((a) => [a.id, a.enabled, a.default])).toEqual([
    ["claude", true, true],
    ["opencode", true, false],
  ])
  await expect(api.setAgents({ enabled: ["claude"], default: "opencode" })).rejects.toBeInstanceOf(ApiError)
  await api.setAgents({ enabled: ["opencode"], default: "opencode" })
  expect((await api.listAgents()).map((a) => a.enabled)).toEqual([false, true])
  await api.resetAgents()
  expect((await api.listAgents()).every((a) => a.enabled)).toBe(true)
  const input = { id: "acme", name: "Acme", args: ["acme", "dev time"], prompt: "none" as const, hosts: [], env: [] }
  expect((await api.createAgent(input)).command).toBe("acme 'dev time'")
  await expect(api.createAgent(input)).rejects.toBeInstanceOf(ApiError)
  expect((await api.updateAgent("acme", { ...input, name: "Acme 2" })).name).toBe("Acme 2")
  await api.setAgents({ enabled: ["claude", "acme"], default: "acme" })
  await expect(api.deleteAgent("acme")).rejects.toBeInstanceOf(ApiError)
  await api.setAgents({ enabled: ["claude", "acme"], default: "claude" })
  await api.deleteAgent("acme")
  expect((await api.listAgents()).map((a) => a.id)).toEqual(["claude", "opencode"])
  await api.resetAgents()
  const { limits, defaults } = await api.getLimits()
  await api.setLimits({ ...limits, sandboxesPerUser: 9 })
  expect((await api.getLimits()).limits.sandboxesPerUser).toBe(9)
  await api.resetLimits()
  expect((await api.getLimits()).limits).toEqual(defaults)
})

it("libera, desliga e remove destinos de rede", async () => {
  const api = createDemoApi()
  expect((await api.listNetworkBlocks()).length).toBe(2)
  const added = await api.allowNetworkHost("https://download.oracle.com/java")
  expect(added).toMatchObject({ host: "download.oracle.com", source: "admin", allowed: true })
  expect((await api.listNetworkBlocks()).map((b) => b.host)).not.toContain("download.oracle.com")
  await api.removeNetworkHost("pypi.org")
  expect((await api.listNetworkHosts()).find((h) => h.host === "pypi.org")).toMatchObject({ allowed: false })
  await api.allowNetworkHost("pypi.org")
  expect((await api.listNetworkHosts()).find((h) => h.host === "pypi.org")).toMatchObject({ allowed: true })
  await api.removeNetworkHost("download.oracle.com")
  await expect(api.removeNetworkHost("download.oracle.com")).rejects.toBeInstanceOf(ApiError)
  await expect(api.allowNetworkHost("localhost")).rejects.toBeInstanceOf(ApiError)
  expect((await api.allowNetworkHost("*.Exemplo.com")).host).toBe(".exemplo.com")
})

it("agenda, pausa, executa e remove uma tarefa", async () => {
  const api = createDemoApi()
  const req = {
    name: "Dependências",
    repoUrl: "",
    blueprint: "linux-claude",
    agent: "",
    permissionMode: "bypassPermissions",
    instructions: "atualize",
    cron: "0 9 * * 1",
    timeZone: "America/Sao_Paulo",
    paused: false,
    teamId: "",
  }
  const { id, nextRunAt } = await api.saveSchedule(null, req)
  expect(nextRunAt).not.toBeNull()
  await api.runSchedule(id)
  await api.saveSchedule(id, { ...req, paused: true })
  expect(await api.listSchedules()).toMatchObject([{ id, nextRunAt: null, lastEvent: "execução iniciada" }])
  await api.deleteSchedule(id)
  expect(await api.listSchedules()).toEqual([])
  await expect(api.runSchedule(id)).rejects.toThrow()
})

it("mostra a que a sandbox está ligada", async () => {
  const api = createDemoApi()
  expect((await api.getWork("sbx-api")).links.map((l) => l.ref)).toEqual(["empresa/api#128", "!42", "AUTH-45"])
  expect((await api.getWork("sbx-web")).links).toEqual([])
})

it("renomeia a sandbox", async () => {
  const api = createDemoApi()
  await api.renameSandbox("sbx-web", "Novo menu")
  expect((await api.listSandboxes()).find((s) => s.id === "sbx-web")?.title).toBe("Novo menu")
})

it("liga e desliga os avisos no Google Chat", async () => {
  const api = createDemoApi()
  expect(await api.getNotifications()).toEqual({ googleChat: false })
  await expect(api.connectGoogleChat("https://evil.com")).rejects.toBeInstanceOf(ApiError)
  await api.connectGoogleChat("https://chat.googleapis.com/v1/spaces/A/messages?key=k&token=t")
  expect(await api.getNotifications()).toEqual({ googleChat: true })
  await api.disconnectGoogleChat()
  expect(await api.getNotifications()).toEqual({ googleChat: false })
})

it("cuida dos times e devolve as sandboxes deles ao dono", async () => {
  const api = createDemoApi({ now: fixedNow, activityRate: 0 })
  const [pay] = await api.listTeams()
  const theirs = (await api.listSandboxes()).find((s) => s.teamId === pay.id && s.id === "sbx-relatorio")!
  expect(theirs.can).not.toContain("sandbox:open")
  expect((await api.me()).teams).toMatchObject([{ id: pay.id, role: "member" }])

  await expect(api.createTeam("pagamentos")).rejects.toMatchObject({ status: 409 })
  const web = await api.createTeam("Web")
  await expect(api.addTeamMember(web.id, "nao@x.com", "member")).rejects.toMatchObject({ status: 422 })
  await api.addTeamMember(web.id, "BIA@example.com", "member")
  await expect(api.addTeamMember(web.id, "bia@example.com", "member")).rejects.toMatchObject({ status: 409 })
  await api.setTeamMember(web.id, "bia", "maintainer")
  await expect(api.setTeamMember(web.id, "nao", "member")).rejects.toMatchObject({ status: 404 })
  expect(await api.listTeamMembers(web.id)).toMatchObject([{ userId: "bia", role: "maintainer" }])
  await api.removeTeamMember(web.id, "bia")
  expect(await api.updateTeam(web.id, { name: "Site", policy: { maintainersEdit: false } })).toMatchObject({
    name: "Site",
    members: 0,
  })

  await api.deleteTeam(pay.id)
  await expect(api.deleteTeam(pay.id)).rejects.toMatchObject({ status: 404 })
  expect((await api.listSandboxes()).every((s) => !s.teamId)).toBe(true)
  await api.setOrganization({ name: "Outra", policy: { maintainersEdit: false } })
  expect(await api.getOrganization()).toEqual({ name: "Outra", policy: { maintainersEdit: false } })
})

it("cria, limita e revoga tokens de API na demonstração", async () => {
  const api = createDemoApi({ now: fixedNow, activityRate: 0 })
  const req = { name: "Novo", scopes: ["tasks:read"], expiresInDays: 7 }
  const created = await api.createApiToken(req)
  expect(created.secret.endsWith(created.hint)).toBe(true)
  await expect(api.createApiToken(req)).rejects.toMatchObject({ code: "conflict" })
  expect((await api.listApiTokens()).every((t) => t.ownerId === "demo")).toBe(true)
  await api.revokeApiToken(created.id)
  expect((await api.listAllApiTokens()).some((t) => t.id === created.id)).toBe(false)
  await api.changePassword("x", "y")
  expect(await api.listApiTokens()).not.toEqual([])
  await api.changePassword("x", "y", true)
  expect(await api.listApiTokens()).toEqual([])
  expect(await api.listAllApiTokens()).not.toEqual([])
  await api.setApiTokenPolicy({ enabled: false, maxDays: 10, loginDays: 30 })
  await expect(api.getApiTokenPolicy()).resolves.toEqual({ enabled: false, maxDays: 10, loginDays: 30 })
})

it("cria, testa, reenvia e apaga webhooks na demonstração", async () => {
  const api = createDemoApi()
  const req = { name: "CI", url: "https://ci.example.com/x", scope: "personal" as const, events: ["task.failed"] }
  const created = await api.createWebhook(req)
  expect(created).toMatchObject({ host: "ci.example.com", state: "active" })
  expect(created.secret).toMatch(/^whsec_/)
  await api.pingWebhook(created.id)
  const [ping] = (await api.listWebhookDeliveries(created.id)).items
  expect(ping).toMatchObject({ type: "ping", status: "delivered" })
  await api.resendWebhookDelivery(created.id, ping.id)
  expect((await api.listWebhookDeliveries(created.id)).items.map((d) => d.eventId)).toEqual([
    ping.eventId,
    ping.eventId,
  ])
  await expect(api.resendWebhookDelivery(created.id, "nao")).rejects.toMatchObject({ code: "not_found" })
  expect((await api.rotateWebhookSecret(created.id)).secret).not.toBe(created.secret)
  expect(await api.updateWebhook("whk-painel", { state: "active" })).not.toHaveProperty("failingSince")
  await api.deleteWebhook(created.id)
  await expect(api.updateWebhook(created.id, {})).rejects.toMatchObject({ code: "not_found" })
  await api.setWebhookPolicy({ enabled: false, hosts: ["ci.example.com"] })
  expect(await api.getWebhookPolicy()).toEqual({ enabled: false, hosts: ["ci.example.com"] })
  expect((await api.listWebhooks()).every((w) => w.blocked === "policy")).toBe(true)
})

it("a conta do time só entra sozinha para quem não tem nenhuma, e vem antes num gatilho novo", async () => {
  const api = createDemoApi()
  const repo = "https://gitlab.com/acme/pagamentos"
  const teamId = "team-pagamentos"
  expect(await api.listConnections()).toEqual([])
  expect(await api.matchConnection(repo, { teamId })).toMatchObject({ connectionId: "con-robo" })
  expect(await api.matchConnection(repo)).toMatchObject({ connectionId: "", candidates: [] })
  const unattended = { teamId, unattended: true }
  expect(await api.matchConnection(repo, unattended)).toMatchObject({ connectionId: "con-robo" })
  // Sem conta pessoal nem alguém liberado, ninguém comandaria o agente.
  const trigger = { repoUrl: repo, blueprint: "auto", teamId }
  await expect(api.createTrigger(trigger)).rejects.toMatchObject({ code: "connection_without_commander" })
  const lent = await api.createTrigger({ ...trigger, allowedUsers: ["bia", "acme-pagamentos-bot"] })
  expect(lent).toMatchObject({ teamAccount: "acme-pagamentos-bot", commanders: ["bia"], blocked: "" })
  expect(lent.ignoredUsers).toEqual(["acme-pagamentos-bot"])
  await expect(api.updateTrigger(lent.id, { allowedUsers: [] })).rejects.toMatchObject({ status: 412 })

  const mine = await api.createConnection({ provider: "gitlab", token: "glpat-x", repositories: ALL_REPOS })
  const match = await api.matchConnection(repo, { teamId })
  expect(match.connectionId).toBe(mine.id)
  expect(match.candidates.map((c) => c.id)).toEqual([mine.id, "con-robo"])
  expect(await api.matchConnection(repo, unattended)).toMatchObject({ connectionId: "con-robo" })
  expect(await api.matchConnection(repo, { ...unattended, existing: true })).toMatchObject({ connectionId: mine.id })

  const { name } = await api.getOrganization()
  await api.setOrganization({ name, policy: { maintainersEdit: false } })
  expect((await api.listTeamAccounts(teamId)).rules).toEqual({ enabled: false, anyRepo: false })
  expect((await api.matchConnection(repo, { teamId })).candidates).toHaveLength(1)
})

it("compartilha uma sessão, mostra quem entrou e para", async () => {
  let t = fixedNow()
  const api = createDemoApi({ now: () => t, activityRate: 0 })
  const shares = async () => (await api.getSessionShares("sbx-api", "fix-auth")).shares
  await expect(api.shareSession("sbx-api", "fix-auth", { email: "x@x.com", seconds: 60 })).rejects.toBeInstanceOf(
    ApiError
  )
  const [made] = await api.shareSession("sbx-api", "fix-auth", { teamId: "team-pagamentos", seconds: 60 })
  expect(made).toMatchObject({ name: "Bia Campos", watching: false })
  t += 5_000
  expect(await shares()).toMatchObject([{ id: made.id, watching: true }])
  // Convidar de novo só troca o prazo.
  const [again] = await api.shareSession("sbx-api", "fix-auth", { email: "bia@example.com", seconds: 600 })
  expect(again.id).toBe(made.id)
  const [changed] = await api.shareSession("sbx-api", "fix-auth", { email: "bia@example.com", level: "suggest" })
  expect(changed).toMatchObject({ id: again.id, level: "suggest", expiresAt: again.expiresAt })
  await api.stopShare("sbx-api", made.id)
  expect(await shares()).toEqual([])
  // Sem prazo, só quem já tem convite, e fica o dele.
  await expect(api.shareSession("sbx-api", "fix-auth", { email: "bia@example.com" })).rejects.toBeInstanceOf(ApiError)
  await api.shareSession("sbx-api", "fix-auth", { teamId: "team-pagamentos", seconds: 60 })
  t += 61_000
  expect(await shares()).toEqual([])
  await api.shareSession("sbx-api", "fix-auth", { teamId: "team-pagamentos", seconds: 60 })
  await api.stopSharing("sbx-api", "fix-auth")
  expect(await shares()).toEqual([])
  expect(await api.listSharedSessions()).toHaveLength(1)
  await api.setOrganization({ name: "Acme", policy: { maintainersEdit: false, sharing: { watch: false } } })
  await expect(
    api.shareSession("sbx-api", "fix-auth", { teamId: "team-pagamentos", seconds: 60 })
  ).rejects.toMatchObject({ status: 403 })
})

it("sugere, aceita, copia, recusa e retira", async () => {
  let t = fixedNow()
  const api = createDemoApi({ now: () => t, activityRate: 0 })
  const pending = async () => (await api.getSessionShares("sbx-api", "fix-auth")).suggestions
  const bia = { email: "bia@example.com", seconds: 3600 }
  await api.shareSession("sbx-api", "fix-auth", bia)
  t += 10_000
  expect(await pending()).toEqual([]) // só para ver
  await api.shareSession("sbx-api", "fix-auth", { ...bia, level: "suggest" })
  const [first] = await pending()
  expect(first.text).toMatch(/^Sugestão de Bia Campos: /)
  expect(first).not.toHaveProperty("shareId")
  await expect(api.acceptSuggestion("sbx-api", first.id, { digest: first.digest })).resolves.toMatchObject({
    state: "accepted",
    delivery: "sent",
  })
  expect(await pending()).toEqual([])
  await expect(api.refuseSuggestion("sbx-api", first.id)).rejects.toMatchObject({ code: "suggestion_answered" })

  await expect(api.suggest("shrdemo", " ")).rejects.toMatchObject({ status: 422 })
  const mine = [
    await api.suggest("shrdemo", "um\ndois"),
    await api.suggest("shrdemo", "b"),
    await api.suggest("shrdemo", "c"),
  ]
  expect(mine[0].text).toBe("Sugestão de Dev Demonstração: um dois")
  await expect(api.suggest("shrdemo", "d")).rejects.toMatchObject({ status: 429 })
  await api.withdrawSuggestion("shrdemo", mine[0].id)
  await api.acceptSuggestion("x", mine[1].id, { digest: "", copied: true })
  t += 16_000
  expect((await api.listSuggestions("shrdemo")).map((s) => s.delivery ?? s.state)).toEqual([
    "withdrawn",
    "copied",
    "sent",
  ])

  await api.setOrganization({ name: "Acme", policy: { maintainersEdit: false, sharing: { suggest: false } } })
  await expect(api.shareSession("sbx-api", "fix-auth", { ...bia, level: "suggest" })).rejects.toMatchObject({
    code: "suggest_not_allowed",
  })
})

it("passa um trabalho adiante e aceita o que recebeu, com o resumo", async () => {
  const api = createDemoApi({ now: fixedNow, activityRate: 0 })
  const offer = { email: "bia@example.com", branch: "fix/login-timeout", commit: "3f2a7c1", summary: "Falta o teste" }
  await expect(api.offerHandoff("sbx-api", offer)).rejects.toMatchObject({ code: "unsent_work" })
  await expect(api.offerHandoff("sbx-api", { ...offer, email: "x@example.com" })).rejects.toMatchObject({ status: 422 })
  await api.offerHandoff("sbx-api", { ...offer, leaveUnsent: true })
  expect((await api.getHandoff("sbx-api")).offer?.name).toBe("Bia Campos")
  await api.cancelHandoff("sbx-api")
  expect((await api.getHandoff("sbx-api")).offer).toBeUndefined()

  const [received] = await api.listHandoffs()
  const made = await api.acceptHandoff(received.id, { teamId: received.teams?.[0] })
  expect(made).toMatchObject({ title: received.title, branch: received.branch, teamId: "team-pagamentos" })
  expect((await api.getSandboxBrief(made.id))?.text).toBe(received.summary)
  expect(await api.getSandboxBrief("sbx-api")).toBeNull()
  expect(await api.listHandoffs()).toEqual([])
  await expect(api.refuseHandoff(received.id)).rejects.toMatchObject({ status: 404 })

  await api.setOrganization({ name: "Acme", policy: { maintainersEdit: false, sharing: { handoff: false } } })
  expect((await api.getHandoff("sbx-api")).blocked).toBe("A organização não deixa passar o trabalho adiante.")
})

describe("segurança das imagens na demonstração", () => {
  it("impede a versão com falha crítica, até a exceção", async () => {
    const api = createDemoApi({ now: fixedNow, activityRate: 0 })
    const open = () => api.getBlueprint("snap-demoapi")
    expect(await open()).toMatchObject({
      version: 1,
      versions: [{ version: 2, status: "blocked" }, { status: "ready" }],
    })
    const [flaw] = await api.listImageFindings("snap-demoapi", 2)
    expect(flaw).toMatchObject({ package: "lodash", severity: "CRITICAL", group: "own", blocking: true })

    const accepted = await api.createImageException({
      scope: "blueprint",
      targetId: "snap-demoapi",
      kind: "vulnerability",
      vulnId: flaw.id,
      package: flaw.package,
      reason: "Só roda no build.",
      days: 30,
    })
    expect(await open()).toMatchObject({ version: 2 })
    expect((await api.listImageFindings("snap-demoapi", 2))[0].group).toBe("excepted")
    await api.revokeImageException(accepted.id)
    expect(await open()).toMatchObject({ version: 1 })
    expect((await api.listImageExceptions())[0].revokedAt).toBeTruthy()
  })

  it("relata as imagens sem uso, apaga uma e recupera o disco", async () => {
    const api = createDemoApi({ now: fixedNow, activityRate: 0 })
    const before = await api.getImageCleanup()
    expect(before.leftovers[0].deletesAt).toBeUndefined()
    const { leftovers } = await api.setImageCleanup({ mode: "delete" })
    expect(leftovers[0].deletesAt).toBeTruthy()
    await api.deleteImageLeftover(leftovers[0].ref)
    const after = await api.getImageCleanup()
    expect(after.totalBytes).toBe(before.totalBytes - leftovers[0].bytes)
    expect(after.disk!.pendingBytes).toBe(before.disk!.pendingBytes + leftovers[0].bytes)
    await expect(api.deleteImageLeftover("outra")).rejects.toMatchObject({ status: 404 })
    await api.compactRegistry()
    expect((await api.getImageCleanup()).disk).toMatchObject({ pending: false, pendingBytes: 0 })
  })

  it("mostra a chave e a troca, e pede para esperar a próxima verificação", async () => {
    const api = createDemoApi({ now: fixedNow, activityRate: 0 })
    const { signingKey } = await api.getImageSecurity()
    const { key, refused } = await api.rotateSigningKey(true)
    expect(key).not.toBe(signingKey)
    expect(refused).toBe(4)
    expect((await api.rotateSigningKey(false)).refused).toBe(0)
    await expect(api.scanBlueprint("snap-demoapi", 2)).rejects.toMatchObject({ status: 409 })
  })
})

it("restringe a rede de um blueprint e recusa a revisão velha", async () => {
  const api = createDemoApi()
  const [{ id }] = await api.listBlueprints()
  expect(await api.getBlueprintNetwork(id)).toMatchObject({ restricted: false, hosts: [], revision: 0 })
  const saved = await api.setBlueprintNetwork(id, { hosts: ["pypi.org", "fora.example.com"], revision: 0 })
  expect(saved).toMatchObject({
    revision: 1,
    hosts: [
      { host: "fora.example.com", status: "outside" },
      { host: "pypi.org", status: "active" },
    ],
  })
  expect(saved.warnings).toHaveLength(1)
  await expect(api.setBlueprintNetwork(id, { hosts: [], revision: 0 })).rejects.toMatchObject({
    code: "network_list_changed",
  })
  const team = await api.setBlueprintNetwork(id, { hosts: ["registry.example.com"], revision: 1 })
  expect(team.hosts[0]).toMatchObject({ status: "team", teams: ["Pagamentos"] })
  await api.clearBlueprintNetwork(id, 2)
  expect((await api.getBlueprintNetwork(id)).restricted).toBe(false)
})

it("pede, aprova e encerra um destino só para um blueprint", async () => {
  const api = createDemoApi({ activityRate: 0 })
  const [sandbox] = await api.listSandboxes()
  const before = await api.getSandboxNetwork(sandbox.id)
  expect(before.blocks.map((b) => b.next)).toEqual(["request", "pending", "request", "none", "request"])
  const { blueprintId } = before
  const host = before.blocks[0].host
  const request = await api.requestNetworkHost({ blueprintId, host, reason: "baixar o JDK" })
  expect(request).toMatchObject({ mine: true, status: "pending" })
  expect((await api.requestNetworkHost({ blueprintId, host, reason: "de novo" })).id).toBe(request.id)
  await api.setBlueprintNetwork(blueprintId, { hosts: ["github.com", host], revision: 0 })
  expect((await api.getBlueprintNetwork(blueprintId)).hosts[0].status).toBe("pending")

  await api.approveNetworkRequest(request.id, { days: 7 })
  await expect(api.rejectNetworkRequest(request.id, "")).rejects.toMatchObject({ code: "network_request_answered" })
  expect((await api.getBlueprintNetwork(blueprintId)).hosts[0]).toMatchObject({ status: "active", granted: true })
  expect((await api.getSandboxNetwork(sandbox.id)).blocks.map((b) => b.host)).not.toContain(host)
  expect((await api.listNetworkGrants()).map((g) => g.host)).toContain(host)
  await api.revokeNetworkGrant(blueprintId, host)
  expect((await api.listNetworkGrants()).map((g) => g.host)).not.toContain(host)

  const other = await api.requestNetworkHost({ blueprintId, host: "x.example.com", reason: "outro destino" })
  await api.withdrawNetworkRequest(other.id)
  expect((await api.listNetworkRequests()).map((r) => r.id)).not.toContain(other.id)
  expect((await api.getNetworkIdentity()).state).toBe("ok")
  expect((await api.listNetworkBlocks())[0].blueprints).toHaveLength(1)
})

it("dá, retoma e devolve o controle de uma sessão", async () => {
  const api = createDemoApi()
  const [made] = await api.shareSession("sbx-api", "fix-auth", { email: "bia@example.com", seconds: 600 })
  await expect(api.giveControl("sbx-api", made.id, 900)).rejects.toMatchObject({ code: "drive_not_allowed" })
  await expect(api.giveControl("sbx-api", "nao", 900)).rejects.toMatchObject({ code: "not_found" })
  const organization = await api.getOrganization()
  await api.setOrganization({ ...organization, policy: { ...organization.policy, sharing: { drive: true } } })
  await api.giveControl("sbx-api", made.id, 900)
  expect((await api.getSessionShares("sbx-api", "fix-auth")).shares[0].control).toMatchObject({ connected: true })
  await api.takeControl("sbx-api", made.id)
  expect((await api.getSessionShares("sbx-api", "fix-auth")).shares[0].control).toBeUndefined()
  expect((await api.listSharedSessions())[0].controlUntil).toBeTruthy()
  await api.returnControl("shrdemo")
  expect((await api.listSharedSessions())[0].controlUntil).toBeUndefined()
})

it("mostra mudanças e anexos a quem acompanha", async () => {
  const api = createDemoApi()
  const [made] = await api.shareSession("sbx-api", "fix-auth", { email: "bia@example.com", seconds: 600 })
  const see = { shareId: made.id, changes: true, attachments: true }
  await expect(api.setShareAccess("sbx-api", "fix-auth", see)).rejects.toMatchObject({ code: "access_not_offered" })
  await api.setShareAccess("sbx-api", "fix-auth", { shareId: made.id, changes: true })
  expect((await api.getSessionShares("sbx-api", "fix-auth")).shares[0]).toMatchObject({
    changes: true,
    attachments: false,
  })
  // O que se desliga vale, mesmo com o resto recusado.
  const off = { shareId: made.id, changes: false, attachments: true }
  await expect(api.setShareAccess("sbx-api", "fix-auth", off)).rejects.toMatchObject({ code: "access_not_offered" })
  expect((await api.getSessionShares("sbx-api", "fix-auth")).shares[0].changes).toBe(false)
  // Quem foi convidado pelo nome não entra no que se faz com o time.
  const team = { teamId: made.teamId!, changes: false, attachments: false }
  await expect(api.setShareAccess("sbx-api", "fix-auth", team)).rejects.toMatchObject({ code: "not_found" })
  const { files } = await api.getSharedChanges("shrdemo")
  expect((await api.getSharedFileDiff("shrdemo", files[0].path)).patch).toContain(files[0].path)
  const [file] = await api.listSharedAttachments("shrdemo")
  const { signal } = new AbortController()
  expect(await (await api.downloadSharedAttachment("shrdemo", file.id, signal)).text()).toContain(file.name)
})

it("mostra e apaga os prints da sandbox da demonstração", async () => {
  const api = createDemoApi()
  const [first, ...rest] = await api.listPrints("sbx-api")
  expect(api.printUrl(first)).toMatch(/^data:image\/svg/)
  expect(decodeURIComponent(api.printUrl(rest[1]))).toContain("Sua sessão expirou")
  await api.deletePrint(first)
  expect(await api.listPrints("sbx-api")).toEqual(rest)
  expect(await api.listPrints("sbx-web")).toEqual([])
})

it("pede o nome completo para um time, aprova e encerra", async () => {
  const api = createDemoApi({ activityRate: 0 })
  const teamId = "team-pagamentos"
  const sandbox = (await api.listSandboxes()).find((s) => s.teamId === teamId)!
  const before = await api.getSandboxNetwork(sandbox.id)
  expect(before).toMatchObject({ team: "Pagamentos", for: ["team", "blueprint"] })
  const { host } = before.blocks.find((b) => b.cause === "wildcard")!
  const request = await api.requestNetworkHost({ teamId, sandboxId: sandbox.id, host, reason: "pacotes do time" })
  expect(request).toMatchObject({ team: "Pagamentos", internal: true, status: "pending" })
  expect((await api.getTeamNetwork(teamId)).waiting).toContain(host)
  await api.approveNetworkRequest(request.id, { forever: true })
  expect((await api.getTeamNetwork(teamId)).hosts.map((h) => h.host)).toContain(host)
  expect((await api.getSandboxNetwork(sandbox.id)).blocks.map((b) => b.host)).not.toContain(host)
  await api.revokeTeamHost(teamId, host)
  expect((await api.getTeamNetwork(teamId)).hosts.map((h) => h.host)).not.toContain(host)
})

it("exporta a auditoria e pede confirmação para guardar por menos tempo", async () => {
  const api = createDemoApi()
  const period = { from: "2000-01-01T00:00:00.000Z", before: "2100-01-01T00:00:00.000Z" }
  expect((await (await api.exportAudit({ format: "csv", ...period })).text()).split("\n").length).toBeGreaterThan(1)
  expect(
    JSON.parse((await (await api.exportAudit({ format: "jsonl", ...period })).text()).split("\n")[0])
  ).toHaveProperty("id")
  const { retention } = await api.getRetention()
  const next = { ...retention, auditDays: 365, taskDays: 90, usageDays: 180 }
  expect(await api.previewRetention(next)).toMatchObject({ shortens: true })
  await expect(api.setRetention(next, false)).rejects.toThrow("confirme")
  await api.setRetention(next, true)
  await expect(api.setRetention(next, true)).rejects.toThrow("outra pessoa")
  expect((await api.getRetention()).retention).toEqual({ ...next, revision: 1 })
})

it("o login de um agente é apagado só pela conta que aparece", async () => {
  const api = createDemoApi()
  const claude = async () => (await api.getAgentLogins()).items[0]
  const { account } = await claude()
  await expect(api.eraseAgentLogin("claude", "outra")).rejects.toMatchObject({ status: 409 })
  await expect(api.confirmAgentLogin("opencode", "")).rejects.toMatchObject({ status: 404 })
  await api.confirmAgentLogin("claude", account)
  await api.eraseAgentLogin("claude", account)
  expect(await claude()).toMatchObject({ state: "none", account: "" })
})

it("mostra e encerra logins, com o prazo da organização", async () => {
  const api = createDemoApi()
  await expect(api.getLoginTime()).resolves.toEqual({ endsIn: 43_200, idleSeconds: 0 })
  const organization = await api.getOrganization()
  await api.setOrganization({
    ...organization,
    policy: { ...organization.policy, login: { maxSeconds: 3600, idleSeconds: 900 } },
  })
  await expect(api.touchLogin()).resolves.toEqual({ endsIn: 3600, idleSeconds: 900, idleIn: 900 })
  await api.endLoginPlace("lgn-2")
  expect(await api.listLoginPlaces()).toHaveLength(2)
  await api.endLoginPlaces(true)
  expect(await api.listLoginPlaces()).toMatchObject([{ current: true }])
  await api.endLoginPlaces(false)
  expect(await api.listLoginPlaces()).toEqual([])
  await expect(api.endPersonLogins("bia")).resolves.toEqual({ ended: 2 })
  await expect(api.endPersonLogins("nada")).rejects.toMatchObject({ status: 404 })
})

it("o perfil Restrito não abre o que já é mais fechado", async () => {
  const api = createDemoApi()
  const organization = await api.getOrganization()
  await api.setOrganization({ ...organization, policy: { ...organization.policy, login: { idleSeconds: 900 } } })
  const { changes, kept, stricter } = await api.comparePolicy({ profile: "restricted" })
  expect(stricter).toEqual([{ rule: "login.idleSeconds", value: 900 }])
  expect(kept.map((k) => k.rule)).not.toContain("login.idleSeconds")
  expect(changes.filter((c) => c.direction === "loosened")).toEqual([])
})

it("um playbook vira pedido da primeira sessão e trabalho de gatilhos e agendamentos", async () => {
  const api = createDemoApi({ now: fixedNow, activityRate: 0 })
  const usesOf = async () => (await api.getProfile("organization")).playbooks.map((p) => p.uses)
  const [before] = await usesOf()
  const { id } = await api.createSandbox({ blueprint: "auto", prompt: "Corrija", playbookId: "prf-defeito" })
  await expect(api.getSandboxPrompt(id)).resolves.toMatchObject({ text: "Corrija" })
  await api.createSession(id, undefined, undefined, { withPrompt: true })
  await expect(api.getSandboxPrompt(id)).resolves.toBeNull()
  await expect(usesOf()).resolves.toEqual([before! + 1])

  const playbook = { id: "prf-defeito", version: 1, values: { gravidade: "alta" }, event: { sintoma: "body" as const } }
  const trigger = await api.createTrigger({
    source: "custom",
    name: "Alertas",
    repoUrl: "",
    blueprint: "auto",
    playbook,
  })
  expect(trigger.instructions).toContain("[O que acontece: texto do evento]")
  const request = {
    name: "Semanal",
    repoUrl: "",
    blueprint: "auto",
    agent: "",
    permissionMode: "",
    instructions: "",
    cron: "0 9 * * 1",
    timeZone: "UTC",
    paused: false,
    teamId: "",
  }
  const values = { sintoma: "lento", gravidade: "baixa" }
  const schedule = await api.saveSchedule(null, { ...request, playbook: { ...playbook, values, event: {} } })
  const uses = await api.getPlaybookUses("prf-defeito")
  expect(uses.uses.map((u) => [u.name, u.schedule])).toEqual([
    ["Alertas", false],
    ["Semanal", true],
  ])
  // Pausar não solta o playbook; outras instruções, sim.
  const paused = await api.saveSchedule(schedule.id, { ...request, instructions: schedule.instructions, paused: true })
  expect(paused.playbook?.version).toBe(1)
  const loose = await api.saveSchedule(schedule.id, { ...request, instructions: "Outra coisa" })
  expect(loose.playbook).toBeUndefined()
  await api.updateTrigger(trigger.id, { instructions: "Só responda" })
  await expect(api.getPlaybookUses("prf-defeito")).resolves.toEqual({ uses: [], others: 0 })
  const missing = { ...playbook, id: "nenhum" }
  await expect(api.updateTrigger(trigger.id, { playbook: missing })).rejects.toMatchObject({ status: 404 })
})

it("abre o preview de uma porta a quem acompanha", async () => {
  const api = createDemoApi()
  const [made] = await api.shareSession("sbx-api", "fix-auth", { email: "bia@example.com", seconds: 600 })
  const at = { shareId: made.id, previewPort: 3000 }
  await expect(api.setShareAccess("sbx-api", "fix-auth", at)).rejects.toMatchObject({ code: "access_not_offered" })
  const organization = await api.getOrganization()
  await api.setOrganization({ ...organization, policy: { ...organization.policy, sharing: { preview: true } } })
  await api.setShareAccess("sbx-api", "fix-auth", at)
  expect((await api.getSessionShares("sbx-api", "fix-auth")).shares[0].previewPort).toBe(3000)
  await api.setShareAccess("sbx-api", "fix-auth", { ...at, previewPort: 0 })
  expect((await api.getSessionShares("sbx-api", "fix-auth")).shares[0].previewPort).toBeUndefined()
  expect((await api.openSharedPreview("shrdemo")).url).toContain("shrdemo-3000")
})

it("um time usa o App instalado, e a conta dele passa do token para o App", async () => {
  const api = createDemoApi({ now: fixedNow, activityRate: 0 })
  const teamId = "team-pagamentos"
  expect((await api.listTeamInstallations(teamId)).items).toEqual([])
  const app = await api.createCodeApp({ provider: "github", clientId: "Iv1", clientSecret: "s" })
  await api.updateCodeApp(app.id, { privateKey: "PEM" })
  const [found] = (await api.listTeamInstallations(teamId)).items
  const choice = { appId: found.id, installationId: found.installations[0].id }
  expect((await api.listInstallationRepositories(teamId, choice)).items).toContain("acme/api")
  await expect(
    api.listInstallationRepositories(teamId, { ...choice, installationId: found.installations[1].id })
  ).rejects.toMatchObject({ status: 422 })
  await expect(api.listInstallationRepositories(teamId, { ...choice, appId: "outra" })).rejects.toMatchObject({
    status: 422,
  })
  const repositories = { all: false, only: ["github.com/acme/api"] }
  const robot = await api.installTeamAccount(teamId, { ...choice, repositories })
  expect(robot).toMatchObject({ auth: "installation", username: "acme-agentes[bot]", default: true })
  await expect(api.installTeamAccount(teamId, { ...choice, repositories })).rejects.toMatchObject({ status: 409 })

  await api.updateConnection(robot.id, { token: "ghp_robo" }, teamId)
  const previous = repositories
  await expect(
    api.reinstallTeamAccount(teamId, robot.id, { ...choice, repositories: { ...repositories, previous } })
  ).resolves.toMatchObject({ id: robot.id, auth: "installation" })
  const other = await api.createConnection({ provider: "github", token: "ghp_x", repositories }, teamId)
  const move = { ...choice, repositories: { ...repositories, previous } }
  await expect(api.reinstallTeamAccount(teamId, other.id, move)).rejects.toMatchObject({ code: "identity_change" })
  await expect(api.reinstallTeamAccount(teamId, other.id, { ...move, confirm: true })).resolves.toMatchObject({
    username: "acme-agentes[bot]",
  })
})

it("SCIM: troca o token sem parar, com dois valendo no máximo", async () => {
  const api = createDemoApi()
  expect((await api.getDirectory("idp-x")).enabled).toBe(false)
  await api.setDirectory("idp-x", { enabled: true, claim: "oid", maxBlocksPerHour: 0, maxLeavesPerHour: 0 })
  const first = await api.createDirectoryToken("idp-x", 0)
  expect(first.expiresAt).toBeUndefined()
  const second = await api.createDirectoryToken("idp-x", 90)
  const { claim, tokens } = await api.getDirectory("idp-x")
  expect(claim).toBe("oid")
  expect(tokens.map((t) => [t.id, !!t.expiresAt])).toEqual([
    [second.id, true],
    [first.id, true],
  ])
  await expect(api.createDirectoryToken("idp-x", 0)).rejects.toMatchObject({ code: "conflict" })
  await api.revokeDirectoryToken("idp-x", first.id)
  expect((await api.getDirectory("idp-x")).tokens).toHaveLength(1)
})

it("grupos do login: guarda as ligações, que respondem por quem veio delas", async () => {
  const api = createDemoApi()
  const fixed = async () => (await api.listTeamMembers("team-pagamentos")).find((m) => m.userId === "bia")?.fixed
  expect(await fixed()).toBe(true)
  const { claim, adminGroup, links } = await api.getLoginGroups("sso")
  await api.setLoginGroups("sso", { source: "login", claim: "", adminGroup, links })
  expect(await fixed()).toBe(false)
  await api.setLoginGroups("sso", { source: "scim", claim, adminGroup, links })
  expect(await fixed()).toBe(true)
  await api.deleteTeam("team-pagamentos")
  expect((await api.getLoginGroups("sso")).links).toEqual([])
  expect(await api.getLoginGroups("idp-x")).toEqual({
    provider: "idp-x",
    source: "login",
    scim: false,
    received: [],
    claim: "",
    adminGroup: "",
    links: [],
    revision: "0",
  })
})

it("liga, renova e desliga o segundo fator, e zera o de outra pessoa", async () => {
  const api = createDemoApi()
  await expect(api.getSecondFactor()).resolves.toEqual({ enabled: false, recoveryLeft: 0, required: false })
  expect((await api.startSecondFactor("s", "")).uri).toContain("otpauth://")
  expect((await api.startLoginFactor()).secret).not.toBe("")
  await expect(api.confirmSecondFactor("1", false)).rejects.toMatchObject({ code: "wrong_code" })
  expect((await api.confirmSecondFactor("123456", true)).recoveryCodes).toHaveLength(10)
  await expect(api.listApiTokens()).resolves.toEqual([])
  await expect(api.getSecondFactor()).resolves.toMatchObject({ enabled: true, recoveryLeft: 10 })
  const { recoveryCodes } = await api.renewRecoveryCodes("s", "1")
  expect(new Set(recoveryCodes)).toHaveLength(10)
  // O mesmo formato dos de verdade: a tela é revista com eles.
  for (const code of recoveryCodes) expect(code).toMatch(/^([a-z2-7]{4}-){3}[a-z2-7]{4}$/)
  await api.disableSecondFactor("s", "1")
  await expect(api.getSecondFactor()).resolves.toMatchObject({ enabled: false })
  await expect(api.finishLogin("1")).resolves.toEqual({ recoveryCodes: [] })
  await api.resetPersonSecondFactor("caio")
  expect((await api.getAccess()).people.find((p) => p.id === "caio")?.secondFactor).toBe(false)
})

it("simula o canal de chat e a conta de cada pessoa", async () => {
  vi.useFakeTimers()
  try {
    const api = createDemoApi()
    expect((await api.listChatChannels()).map((c) => [c.service, c.enabled])).toEqual([
      ["slack", true],
      ["google-chat", false],
    ])
    await expect(api.setChatChannel("google-chat", { enabled: true })).rejects.toBeInstanceOf(ApiError)
    await api.setChatChannel("google-chat", { enabled: true, secrets: { serviceAccount: "{}" } })
    await api.testChatChannel("google-chat")
    expect((await api.createChatCode("slack")).code).toMatch(/^\w{5}-\w{5}$/)
    await vi.advanceTimersByTimeAsync(8_000)
    const linked = async () => (await api.listChatAccounts()).items.map((a) => [a.service, a.linked])
    expect(await linked()).toEqual([
      ["slack", true],
      ["google-chat", false],
    ])
    await api.unlinkChatAccount("slack")
    await api.deleteChatChannel("google-chat")
    expect(await linked()).toEqual([["slack", false]])
  } finally {
    vi.useRealTimers()
  }
})

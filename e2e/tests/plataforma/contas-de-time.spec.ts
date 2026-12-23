import { randomBytes } from "node:crypto"
import type { Page } from "@playwright/test"

import { Api } from "../../support/api.ts"
import { logsOf } from "../../support/docker.ts"
import { platform, REPO_URL } from "../../support/platform.ts"
import { commitMessage, readsFromScm, receivedByScm } from "../../support/scm.ts"
import { expect, test, type Person } from "../../support/test.ts"
import { expectConnected, openSession, sandboxAction, signIn, TerminalPage } from "../../support/ui.ts"

const TITLE = "API da acme"

async function openSection(page: Page, name: string) {
  await page.getByRole("button", { name: "Configurações" }).click()
  await page
    .getByRole("navigation", { name: "Seções das configurações" })
    .getByRole("button", { name, exact: true })
    .click()
}

async function openTeam(page: Page, team: string) {
  await openSection(page, "Times")
  await page.getByRole("button", { name: new RegExp(`^${team}`) }).click()
}

async function blueprintsOf(person: Person) {
  return person.api.fetch("GET", "/api/v1/blueprints").then((r) => r.text())
}

/** Um time com quem cuida dele e um membro. */
async function newTeam(admin: Api, maintainer: Person, member: Person) {
  const name = `Pagamentos ${randomBytes(4).toString("hex")}`
  const { id } = await admin.send<{ id: string }>("POST", "/api/v1/teams", { name })
  await admin.send("POST", `/api/v1/teams/${id}/members`, { email: maintainer.email, role: "maintainer" })
  await admin.send("POST", `/api/v1/teams/${id}/members`, { email: member.email, role: "member" })
  return { id, name }
}

async function setTeamAccounts(admin: Api, teamAccounts: boolean) {
  const { name, policy } = await admin.send<{ name: string; policy: object }>("GET", "/api/v1/organization")
  await admin.send("PUT", "/api/v1/organization", { name, policy: { ...policy, teamAccounts } })
}

// Um de cada vez: cada cenário liga as contas de time e as desliga no fim.
test.describe.configure({ mode: "default" })
test.afterEach(({ admin }) => setTeamAccounts(admin, false))

test("o membro trabalha com o robô do time sem ver o token, e perde o acesso ao sair", async ({
  page,
  browser,
  newPerson,
  admin,
}) => {
  const [boss, bia, ana] = [await newPerson("Gil", "admin"), await newPerson("Bia"), await newPerson("Ana")]
  const robot = `robo-${randomBytes(4).toString("hex")}`
  const team = await newTeam(admin, bia, ana)
  // Cada pessoa no seu navegador.
  const pageOf = async (person: Person) => {
    const own = await (await browser.newContext({ ignoreHTTPSErrors: true })).newPage()
    await signIn(own, person)
    return own
  }

  await test.step("o administrador liga as contas de time", async () => {
    const bosses = await pageOf(boss)
    await openSection(bosses, "Times")
    const allow = bosses.getByRole("switch", { name: "Os times podem ter contas de código" })
    await expect(allow).not.toBeChecked()
    await allow.click()
    await expect(allow).toBeChecked()
    await bosses.context().close()
  })

  const maintainers = await pageOf(bia)
  await test.step("a maintainer cadastra o robô e escolhe o repositório", async () => {
    await openTeam(maintainers, team.name)
    await maintainers.getByRole("button", { name: "Cadastrar conta do time" }).click()
    const form = maintainers.getByRole("form", { name: "Cadastrar conta do time" })
    await expect(form.getByText("As 2 pessoas deste time")).toBeVisible()
    await form.getByLabel("Token de acesso da conta do time").fill(`token-${robot}`)
    await form.getByRole("button", { name: "Cadastrar conta" }).click()
    const list = maintainers.getByRole("form", { name: "Repositórios liberados" })
    await list.getByLabel("Adicionar repositório ou grupo").fill("api")
    await maintainers.getByRole("option", { name: "acme/api" }).click()
    await list.getByRole("button", { name: "Salvar repositórios" }).click()
    await expect(maintainers.getByText("Só em 1 repositório ou grupo")).toBeVisible()
  })

  await test.step("o membro, sem conta, cria a sandbox com ele", async () => {
    await signIn(page, ana)
    await page.getByRole("button", { name: "Nova sandbox" }).click()
    await page.getByLabel("Do que se trata").fill(TITLE)
    await page.getByLabel("Repositório", { exact: true }).fill(REPO_URL)
    await expect(page.getByText(`Para usar a do time ${team.name}`)).toBeVisible()
    await page.getByRole("combobox", { name: "Quem vê" }).click()
    await page.getByRole("option", { name: `Time ${team.name}` }).click()
    await expect(page.getByText(`O agente trabalha como @${robot}`)).toBeVisible()
    await page.getByRole("button", { name: "Criar sandbox" }).click()
    await expectConnected(page, TITLE)
  })

  const terminal = await openSession(page, TITLE, "envio")
  await test.step("busca e publica como o robô, sem o token na sandbox", async () => {
    await terminal.type("buscar")
    await terminal.expectText("busca concluída")
    await terminal.type("enviar")
    await terminal.expectText("envio concluído")
    await terminal.type(`procurar token-${robot}`)
    await terminal.expectText("procura: nada")
    expect((await readsFromScm()).some((r) => r.repo === "acme/api" && r.account === robot)).toBe(true)
  })

  await test.step("o MR diz a pedido de quem foi", async () => {
    const { results } = await ana.api.send<{ results: { id: string }[] }>("GET", "/api/v1/sandboxes")
    await ana.api.send("POST", `/api/v1/sandboxes/${results[0].id}/merge-requests`, {
      sourceBranch: "envio",
      targetBranch: "main",
      title: `Envio de ${robot}`,
    })
    const sent = (await receivedByScm()).find((w) => String(w.body.title).includes(robot))
    expect(sent?.body.description).toContain("a pedido de Ana")
  })

  const blueprint = `API de ${robot}`
  await test.step("o blueprint com o que o robô leu só pode ficar no time", async () => {
    await sandboxAction(page, TITLE, "Salvar como blueprint")
    const dialog = page.getByRole("dialog")
    await expect(dialog.getByText(`conta de código do time ${team.name}`)).toBeVisible()
    await expect(dialog.getByRole("combobox", { name: "Quem vê" })).toHaveCount(0)
    await dialog.getByLabel("Nome").fill(blueprint)
    await dialog.getByRole("button", { name: "Salvar blueprint" }).click()
    await expect(dialog).toHaveCount(0)
    expect(await blueprintsOf(ana)).toContain(blueprint)
  })

  await test.step("o token não aparece na API, na auditoria nem nos registros", async () => {
    const seen = await Promise.all([
      ana.api.fetch("GET", `/api/v1/teams/${team.id}/connections`).then((r) => r.text()),
      bia.api.fetch("GET", `/api/v1/teams/${team.id}/connections`).then((r) => r.text()),
      // Sem a prévia do terminal, onde está o que a própria pessoa procurou acima.
      ana.api
        .send("GET", "/api/v1/sandboxes")
        .then((r) => JSON.stringify(r, (key, value) => (key === "preview" ? undefined : value))),
      admin.fetch("GET", "/api/v1/audit?_limit=200").then((r) => r.text()),
      ...["controlplane", "relay", "egress"].map((s) => logsOf(`${platform.run}-${s}-1`)),
    ])
    expect(seen[0]).toContain(robot)
    expect(seen[3]).toContain("team.connection_create")
    for (const text of seen) expect(text).not.toContain(`token-${robot}`)
  })

  await test.step("fora do time, o próximo git é recusado na mesma sandbox", async () => {
    await maintainers.getByRole("button", { name: /^Tirar Ana/ }).click()
    await maintainers.getByRole("alertdialog").getByRole("button", { name: /^Tirar/ }).click()
    await expect(maintainers.getByText(ana.email)).toHaveCount(0)
    await terminal.type("buscar")
    await terminal.expectText("conecte ou escolha outra conta")
    // O que o robô leu fica com o time, mesmo o que ela salvou.
    expect(await blueprintsOf(ana)).not.toContain(blueprint)
    expect(await blueprintsOf(bia)).toContain(blueprint)
    await sandboxAction(page, TITLE, "Salvar como blueprint")
    // A página aberta ainda não sabe que ela saiu: quem recusa é o servidor.
    const dialog = page.getByRole("dialog")
    await dialog.getByLabel("Nome").fill("Levado")
    await dialog.getByRole("button", { name: "Salvar blueprint" }).click()
    await expect(dialog.getByRole("alert")).toContainText("não faz parte dele")
    await page.reload()
    await sandboxAction(page, TITLE, "Salvar como blueprint")
    await expect(page.getByText("Ele não pode virar blueprint")).toBeVisible()
  })
  await maintainers.context().close()
})

test("apagar a conta do time mostra quem a usa, e a pessoal não entra sozinha", async ({ page, newPerson, admin }) => {
  // Quem cuida do time também trabalha nele.
  const [ana, bia] = [await newPerson("Ana"), await newPerson("Bia")]
  const id = randomBytes(4).toString("hex")
  const [robot, personal] = [`robo-${id}`, `ana-${id}`]
  const team = await newTeam(admin, ana, bia)
  await setTeamAccounts(admin, true)
  await ana.api.send("POST", `/api/v1/teams/${team.id}/connections`, {
    provider: "gitlab",
    token: `token-${robot}`,
    name: "Robô",
    repositories: { all: false, only: ["git.example.com/acme/api"] },
  })
  const accounts = async () =>
    new Set((await readsFromScm()).filter((r) => r.account.endsWith(id)).map((r) => r.account))

  await signIn(page, ana)
  await ana.createSandbox({ title: TITLE, repoUrl: REPO_URL, teamId: team.id })
  await expectConnected(page, TITLE)
  const terminal = await openSession(page, TITLE, "envio")
  await terminal.type("buscar")
  await terminal.expectText("busca concluída")
  await ana.api.send("POST", "/api/v1/connections", {
    provider: "gitlab",
    token: `token-${personal}`,
    name: "Pessoal",
    repositories: { all: true, only: [] },
  })

  await test.step("a tela mostra o que para", async () => {
    await openTeam(page, team.name)
    await page.getByRole("button", { name: "Apagar Robô" }).click()
    const dialog = page.getByRole("alertdialog")
    await expect(dialog.getByRole("button", { name: TITLE })).toBeVisible()
    await expect(dialog.getByText("de Ana")).toBeVisible()
    await dialog.getByRole("button", { name: "Apagar conta" }).click()
    await expect(page.getByRole("button", { name: "Apagar Robô" })).toHaveCount(0)
  })

  await test.step("a sandbox pede outra, e só a escolha da dona a troca", async () => {
    await page.getByRole("button", { name: /^ociosa envio/ }).click()
    await terminal.type("buscar")
    await terminal.expectText("conecte ou escolha outra conta")
    expect(await accounts()).toEqual(new Set([robot]))

    await sandboxAction(page, TITLE, "Trocar conta de código")
    await page.getByRole("combobox", { name: "Conta de código" }).click()
    await page.getByRole("option", { name: "Pessoal" }).click()
    await page.getByRole("button", { name: "Salvar" }).click()
    await expect(page.getByRole("dialog")).toHaveCount(0)
    await terminal.type("buscar")
    await expect.poll(accounts).toEqual(new Set([robot, personal]))
  })
})

interface Trigger {
  id: string
  webhookUrl: string
  secret: string
  teamAccount?: string
  lastEvent: string
  blocked: string
}

test("o gatilho do time age com o robô, a pedido de uma pessoa, e para quando ela sai", async ({
  page,
  newPerson,
  admin,
}) => {
  test.setTimeout(300_000)
  const [bia, ana] = [await newPerson("Bia"), await newPerson("Ana")]
  const id = randomBytes(4).toString("hex")
  const [robot, personal] = [`robo-${id}`, `ana-${id}`]
  const team = await newTeam(admin, bia, ana)
  await setTeamAccounts(admin, true)
  await bia.api.send("POST", `/api/v1/teams/${team.id}/connections`, {
    provider: "gitlab",
    token: `token-${robot}`,
    name: "Robô",
    repositories: { all: false, only: ["git.example.com/acme/api"] },
  })
  await signIn(page, ana)
  await openSection(page, "Automação")

  await test.step("sem conta pessoal, ninguém comandaria o agente", async () => {
    await page.getByRole("button", { name: "Novo gatilho" }).click()
    const form = page.getByRole("form", { name: "Novo gatilho" })
    await form.getByLabel("Repositório").fill(REPO_URL)
    await form.getByRole("combobox", { name: "Quem vê" }).click()
    await page.getByRole("option", { name: `Time ${team.name}` }).click()
    await expect(form.getByText(`O agente trabalha como @${robot}`)).toBeVisible()
    await expect(form.getByText("Ninguém comandaria o agente")).toBeVisible()
    await expect(form.getByRole("button", { name: "Criar gatilho" })).toBeDisabled()
  })

  await test.step("com ela conectada, o robô age e ela comanda", async () => {
    await ana.api.send("POST", "/api/v1/connections", {
      provider: "gitlab",
      token: `token-${personal}`,
      name: "Pessoal",
      repositories: { all: true, only: [] },
    })
    await page.reload()
    await openSection(page, "Automação")
    await page.getByRole("button", { name: "Novo gatilho" }).click()
    const form = page.getByRole("form", { name: "Novo gatilho" })
    await form.getByLabel("Repositório").fill(REPO_URL)
    await form.getByRole("combobox", { name: "Quem vê" }).click()
    await page.getByRole("option", { name: `Time ${team.name}` }).click()
    await expect(form.getByText(`O agente trabalha como @${robot}`)).toBeVisible()
    await expect(form.getByText(`Comandam o agente: @${personal}.`)).toBeVisible()
    await form.getByRole("combobox", { name: "Blueprint" }).click()
    await page.getByRole("option", { name: "Linux + Claude Code" }).click()
    await form.getByRole("button", { name: "Criar gatilho" }).click()
    await expect(form).toHaveCount(0)
  })

  const current = async () => {
    const { results } = await ana.api.send<{ results: Trigger[] }>("GET", "/api/v1/triggers")
    return results[0]
  }
  const { id: triggerId, webhookUrl, teamAccount } = await current()
  expect(teamAccount).toBe(robot)
  const { secret } = await ana.api.send<Trigger>("GET", `/api/v1/triggers/${triggerId}/webhook`)
  const outside = await Api.anonymous()
  const send = async (data: object) => {
    const response = await outside.http.post(webhookUrl, { headers: { "X-Gitlab-Token": secret }, data })
    expect(response.ok(), await response.text()).toBe(true)
  }
  const project = { path_with_namespace: "acme/api" }
  const title = `Corrigir o total ${id}`
  const issue = (iid: number, username: string) => ({
    object_kind: "issue",
    project,
    user: { username },
    object_attributes: { iid, title, description: "O total ignora o desconto.", action: "open" },
    labels: [{ title: "agent" }],
  })
  const note = (username: string, text: string) => ({
    object_kind: "note",
    project,
    user: { username },
    object_attributes: { note: text, noteable_type: "Issue", action: "create" },
    issue: { iid: 71, title },
  })
  const tasks = async () => {
    const { results } = await ana.api.send<{ results: { title: string }[] }>("GET", "/api/v1/tasks")
    return results.filter((t) => t.title === title).length
  }

  await test.step("a issue da pessoa abre a tarefa, e o MR do robô diz a pedido de quem", async () => {
    await send(issue(71, personal))
    await page.reload()
    await openSection(page, "Automação")
    await page.getByRole("row", { name: new RegExp(title) }).getByRole("button", { name: "Acompanhar" }).click({
      timeout: 60_000,
    })
    const terminal = new TerminalPage(page)
    await terminal.type("reler O total ignora o desconto.")
    await terminal.expectText("a tarefa traz isso")
    await send(note(personal, "confira também o frete"))
    await terminal.expectText("confira também o frete")

    const branch = `agent/robo-${id}`
    await terminal.type(`publicar ${branch}`)
    await terminal.expectText("publicado")
    expect(await commitMessage("acme/api", branch)).toMatch(/\nAuthorized-By: Ana.*\nRequested-By: ana-/)
    const mr = (await receivedByScm()).find(
      (r) => r.path.endsWith("/merge_requests") && r.body.source_branch === branch
    )
    // No Markdown, o hífen do usuário sai escapado.
    const requester = personal.replace("-", "\\-")
    expect(mr?.body.description).toContain(`acionado por uma issue, a pedido de ${requester}, autorizado por Ana`)
    const accounts = (await readsFromScm()).filter((r) => r.account.endsWith(id)).map((r) => r.account)
    expect(new Set(accounts)).toEqual(new Set([robot]))
  })

  await test.step("o que o robô escreve não aciona nada", async () => {
    const before = await current()
    await send(note(robot, "recado do próprio robô"))
    await send(issue(72, robot))
    expect((await current()).lastEvent).toBe(before.lastEvent)
    expect(await tasks()).toBe(1)
    await expect(page.getByText("recado do próprio robô")).toHaveCount(0)
  })

  await test.step("fora do time, o gatilho para, sem passar para a conta dela", async () => {
    const { results } = await bia.api.send<{ results: { userId: string; email: string }[] }>(
      "GET",
      `/api/v1/teams/${team.id}/members`
    )
    const { userId } = results.find((m) => m.email === ana.email)!
    await bia.api.send("DELETE", `/api/v1/teams/${team.id}/members/${userId}`)
    await send(issue(73, personal))
    expect((await current()).lastEvent).toContain("não tratado: ")
    expect(await tasks()).toBe(1)
    await page.reload()
    await openSection(page, "Automação")
    await expect(page.getByText(/^Parado: /)).toBeVisible()
    await expect(page.getByRole("button", { name: /^Conta de código apagada/ })).toBeVisible()
  })
  await outside.close()
})

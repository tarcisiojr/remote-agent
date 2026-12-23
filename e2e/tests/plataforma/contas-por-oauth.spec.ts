import { randomBytes } from "node:crypto"
import type { Page } from "@playwright/test"

import type { Api } from "../../support/api.ts"
import { logsOf } from "../../support/docker.ts"
import { platform, REPO_URL } from "../../support/platform.ts"
import { askScm, readsFromScm } from "../../support/scm.ts"
import { expect, test } from "../../support/test.ts"
import { expectConnected, openSession, signIn } from "../../support/ui.ts"

const CALLBACK = `${platform.url}/api/auth/connection`
// Quanto vale cada acesso, em segundos: o cenário passa por mais de um.
const LIFE = 12

/** O que o servidor simulado sabe de uma aplicação (platform/oauth.py). */
interface AppState {
  /** De quem são as autorizações que ainda valem. */
  live: string[]
  /** Todo código, state e token que passou por ela. */
  issued: string[]
  renewals: number
}

const stateOf = (client: string) => askScm<AppState>("autorizacoes/situacao", { client })

/** Uma aplicação só deste cenário, criada no servidor de código. */
async function newApp(host: string) {
  const client = `app-${randomBytes(4).toString("hex")}`
  const secret = `segredo-${randomBytes(8).toString("hex")}`
  await askScm("autorizacoes/cadastrar", { client, secret, host, callback: CALLBACK })
  return { client, secret }
}

interface Account {
  id: string
  username: string
  auth: string
  reconnect?: string
}

const accountsOf = async (api: Api) =>
  (await api.send<{ results: Account[] }>("GET", "/api/v1/connections")).results

/** A página do servidor em que a pessoa autoriza. Quem a serve é o navegador: o servidor simulado só existe na rede da plataforma. */
async function approveAs(page: Page, host: string, username: string) {
  const pattern = new RegExp(`^https://${host.replaceAll(".", "\\.")}/(login/)?oauth/authorize\\?`)
  await page.unroute(pattern)
  await page.route(pattern, async (route) => {
    const { url } = await askScm<{ url: string }>("autorizacoes/autorizar", { page: route.request().url(), username, life: LIFE })
    await route.fulfill({ contentType: "text/html", body: `<a href="${url.replaceAll("&", "&amp;")}">Autorizar</a>` })
  })
}

const approve = (page: Page) => page.getByRole("link", { name: "Autorizar", exact: true }).click()

async function openSection(page: Page, name: string) {
  await page.getByRole("button", { name: "Configurações" }).click()
  await page
    .getByRole("navigation", { name: "Seções das configurações" })
    .getByRole("button", { name, exact: true })
    .click()
}

// Um de cada vez: a aplicação de um servidor vale para a plataforma inteira.
test.describe.configure({ mode: "default" })
test.afterEach(async ({ admin }) => {
  const { items } = await admin.send<{ items: { id: string }[] }>("GET", "/api/v1/code-apps")
  for (const app of items) await admin.send("DELETE", `/api/v1/code-apps/${app.id}`)
})

for (const server of [
  { name: "GitLab", kind: "GitLab", host: "git.example.com", repo: "acme/api", client: "Application ID", secret: "Secret" },
  { name: "GitHub", kind: "GitHub (GitHub App)", host: "github.example.com", repo: "acme/portal", client: "Client ID", secret: "Client secret" },
]) {
  test(`no ${server.name}, a pessoa conecta sem token, o acesso se renova, e apagar o revoga`, async ({
    browser,
    newPerson,
    app,
    person,
  }) => {
    test.setTimeout(180_000)
    const username = `ana-${randomBytes(4).toString("hex")}`
    const created = await newApp(server.host)
    const sandbox = `Pelo ${server.name}`

    await test.step("quem administra cadastra a aplicação", async () => {
      const page = await (await browser.newContext()).newPage()
      await signIn(page, await newPerson("Gil", "admin"))
      await openSection(page, "Acesso")
      await page.getByRole("button", { name: "Cadastrar aplicação" }).click()
      const form = page.getByRole("form", { name: "Cadastrar aplicação" })
      await form.getByRole("combobox", { name: "Servidor" }).click()
      await page.getByRole("option", { name: server.kind, exact: true }).click()
      await form.getByLabel("Endereço", { exact: true }).fill(`https://${server.host}`)
      await expect(form.getByText(CALLBACK)).toBeVisible()
      await form.getByLabel(server.client, { exact: true }).fill(created.client)
      await form.getByLabel(server.secret, { exact: true }).fill(created.secret)
      await form.getByRole("button", { name: "Salvar" }).click()
      await expect(page.getByText(`${server.name} em ${server.host}`, { exact: true })).toBeVisible()
      await page.context().close()
    })

    await test.step("a pessoa autoriza na página do servidor e volta conectada", async () => {
      await approveAs(app, server.host, username)
      await openSection(app, "Contas de código")
      const form = app.getByRole("form", { name: "Conectar conta" })
      if (server.name === "GitHub") {
        await form.getByRole("combobox", { name: "Servidor" }).click()
        await app.getByRole("option", { name: "GitHub", exact: true }).click()
      }
      await expect(form.getByLabel("Token de acesso pessoal")).toHaveCount(0)
      await form.getByRole("button", { name: `Conectar no ${server.name}` }).click()
      await approve(app)
      await expect(app.getByText(`Conectado como @${username}`)).toBeVisible()
      expect(app.url()).toBe(`${platform.url}/`)
      expect(await accountsOf(person.api)).toMatchObject([{ username, auth: "oauth" }])
    })

    await person.createSandbox({ title: sandbox, repoUrl: `https://${server.host}/${server.repo}.git` })
    await app.reload()
    await expectConnected(app, sandbox)
    const terminal = await openSession(app, sandbox, "renovar")
    await test.step("o git segue depois de o primeiro acesso vencer, com a mesma conta", async () => {
      await new Promise((done) => setTimeout(done, LIFE * 1000))
      const before = (await readsFromScm()).filter((r) => r.account === username).length
      expect(before, "a sandbox clonou com a conta").toBeGreaterThan(0)
      await terminal.type("buscar")
      await terminal.expectText("busca concluída")
      expect((await readsFromScm()).filter((r) => r.account === username).length).toBeGreaterThan(before)
      const { live, renewals } = await stateOf(created.client)
      expect(live).toEqual([username])
      expect(renewals).toBeGreaterThan(0)
    })

    await test.step("apagar a conta revoga o acesso no servidor", async () => {
      await openSection(app, "Contas de código")
      await app.getByRole("button", { name: /^Mais ações de / }).click()
      await app.getByRole("menuitem", { name: "Apagar" }).click()
      await app.getByRole("alertdialog").getByRole("button", { name: "Apagar conta" }).click()
      await expect(app.getByText(`Conta apagada, e o acesso no ${server.name}, revogado`)).toBeVisible()
      expect((await stateOf(created.client)).live).toEqual([])
      expect(await accountsOf(person.api)).toEqual([])
    })
  })
}

test("a conta com token passa para a aplicação sem mudar quem a usa, e volta quando o acesso é revogado", async ({
  admin,
  app,
  browser,
  newPerson,
  person,
}) => {
  test.setTimeout(240_000)
  const id = randomBytes(4).toString("hex")
  const [username, other] = [`ana-${id}`, `outra-${id}`]
  const host = "git.example.com"
  const created = await newApp(host)
  const before = await person.api.send<Account>("POST", "/api/v1/connections", {
    provider: "gitlab",
    token: `token-${username}`,
    name: "Trabalho",
    repositories: { all: true, only: [] },
  })
  await person.createSandbox({ title: "Migrada", repoUrl: REPO_URL })
  await admin.send("POST", "/api/v1/code-apps", {
    provider: "gitlab",
    baseUrl: `https://${host}`,
    clientId: created.client,
    clientSecret: created.secret,
  })
  const askToMove = async () => {
    await app.getByRole("button", { name: "Editar Trabalho" }).click()
    await app.getByRole("button", { name: "Autorizar no GitLab" }).click()
  }

  await test.step("autorizar como outro usuário pede confirmação, e desistir não muda nada", async () => {
    await approveAs(app, host, other)
    await openSection(app, "Contas de código")
    await askToMove()
    await approve(app)
    const dialog = app.getByRole("alertdialog", { name: "Esta conta passa a ser outra?" })
    await expect(dialog).toContainText(other)
    await dialog.getByRole("button", { name: "Cancelar" }).click()
    await expect(app.getByText("a conta continua como estava")).toBeVisible()
    expect(await accountsOf(person.api)).toMatchObject([{ id: before.id, username, auth: "token" }])
    await expect.poll(async () => (await stateOf(created.client)).live).toEqual([])
  })

  let used = ""
  await test.step("a autorização que volta para outra pessoa é recusada", async () => {
    await approveAs(app, host, username)
    await askToMove()
    used = (await app.getByRole("link", { name: "Autorizar", exact: true }).getAttribute("href"))!
    const page = await (await browser.newContext()).newPage()
    await signIn(page, await newPerson("Bia"))
    await expect(page.getByRole("button", { name: "Nova sandbox" })).toBeVisible()
    await page.goto(used)
    await expect(page.getByText("A autorização começou em outra sessão")).toBeVisible()
    await page.context().close()
    expect((await stateOf(created.client)).live).toEqual([])
  })

  await test.step("como ela mesma, a conta é a mesma e a sandbox segue", async () => {
    await app.goto("/")
    await openSection(app, "Contas de código")
    await askToMove()
    used = (await app.getByRole("link", { name: "Autorizar", exact: true }).getAttribute("href"))!
    await approve(app)
    await expect(app.getByText(`Conectado como @${username}`)).toBeVisible()
    expect(await accountsOf(person.api)).toMatchObject([{ id: before.id, username, auth: "oauth" }])
    await app.goto(used)
    await expect(app.getByText("A autorização venceu ou já foi usada")).toBeVisible()
    await app.goto("/")
  })

  await expectConnected(app, "Migrada")
  const terminal = await openSession(app, "Migrada", "migrada")
  await terminal.type("buscar")
  await terminal.expectText("busca concluída")
  const { issued } = await stateOf(created.client)
  await terminal.type(`procurar ${issued.at(-2)}`)
  await terminal.expectText("procura: nada")

  await test.step("revogada no servidor, a conta diz para conectar de novo, e volta", async () => {
    await askScm("autorizacoes/revogar", { username })
    // Sem esperar o acesso vencer: o primeiro pedido recusado já diz que ele acabou.
    await terminal.type("buscar")
    await expect.poll(async () => (await accountsOf(person.api))[0].reconnect).toBe("refused")
    await app.reload()
    await app.getByRole("button", { name: "Alertas: 1 conta de código espera você" }).click()
    await app.getByRole("button", { name: /Conta parada/ }).click()
    await expect(app.getByText("Conecte de novo.")).toBeVisible()
    await app.getByRole("button", { name: "Conectar de novo" }).click()
    await approve(app)
    await expect(app.getByText(`Conectado como @${username}`)).toBeVisible()
    await expect(app.getByText("Conecte de novo.")).toHaveCount(0)
    expect((await stateOf(created.client)).live).toEqual([username])
    const reads = async () => (await readsFromScm()).filter((r) => r.account === username).length
    const count = await reads()
    await app.goto("/")
    await app.getByRole("button", { name: /^ociosa migrada/ }).first().click()
    await terminal.type("buscar")
    await expect.poll(reads).toBeGreaterThan(count)
  })

  await test.step("nenhum código, state, token ou segredo aparece na API, na auditoria ou nos registros", async () => {
    const seen = await Promise.all([
      person.api.fetch("GET", "/api/v1/connections").then((r) => r.text()),
      admin.fetch("GET", "/api/v1/code-apps").then((r) => r.text()),
      admin.fetch("GET", "/api/v1/audit?_limit=200").then((r) => r.text()),
      ...["controlplane", "relay", "egress", "web"].map((s) => logsOf(`${platform.run}-${s}-1`)),
    ])
    expect(seen[0]).toContain(username)
    expect(seen[1]).toContain(created.client)
    expect(seen[2]).toContain("connection.")
    const { issued } = await stateOf(created.client)
    expect(issued.length).toBeGreaterThan(8)
    for (const text of seen) for (const secret of [...issued, created.secret]) expect(text).not.toContain(secret)
  })

  await test.step("sem a aplicação, a conta para e diz por quê", async () => {
    const { items } = await admin.send<{ items: { id: string }[] }>("GET", "/api/v1/code-apps")
    await admin.send("DELETE", `/api/v1/code-apps/${items[0].id}`)
    expect(await accountsOf(person.api)).toMatchObject([{ id: before.id, reconnect: "app_gone" }])
    const gone = await person.api.send<{ revocation: string }>("DELETE", `/api/v1/connections/${before.id}`)
    expect(gone.revocation).toBe("failed")
  })
})

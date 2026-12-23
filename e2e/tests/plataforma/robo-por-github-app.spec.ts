import { generateKeyPairSync, randomBytes, randomInt } from "node:crypto"
import type { Page } from "@playwright/test"

import type { Api } from "../../support/api.ts"
import { logsOf } from "../../support/docker.ts"
import { approve, approveAs, newApp } from "../../support/oauth.ts"
import { platform } from "../../support/platform.ts"
import { askScm, readsFromScm } from "../../support/scm.ts"
import { expect, test, type Person } from "../../support/test.ts"
import { expectConnected, openSection, openSession, signIn } from "../../support/ui.ts"

const HOST = "github.example.com"
const [REPO, OTHER] = ["acme/caixa", "acme/estoque"]

/** O que o GitHub simulado sabe de um App (platform/instalacoes.py). */
interface Installed {
  tokens: { value: string; repo: string; permissions: Record<string, string>; live: boolean }[]
  pulls: { repo: string; by: string; head: string; body: string }[]
}

interface Account {
  id: string
  username: string
  auth: string
  reconnect?: string
}

async function setTeamAccounts(admin: Api, teamAccounts: boolean) {
  const { name, policy } = await admin.send<{ name: string; policy: object }>("GET", "/api/v1/organization")
  await admin.send("PUT", "/api/v1/organization", { name, policy: { ...policy, teamAccounts } })
}

let client = ""
// O que o cenário liga vale para a plataforma inteira: desfaz mesmo se ele falhar.
test.afterEach(async ({ admin }) => {
  const { items } = await admin.send<{ items: { id: string }[] }>("GET", "/api/v1/code-apps")
  for (const app of items) await admin.send("DELETE", `/api/v1/code-apps/${app.id}`)
  await setTeamAccounts(admin, false)
  if (client) await askScm("instalacoes/apagar", { client })
  client = ""
})

test("o robô do time passa do token para o App instalado, um repositório por vez, e para quando a instalação para", async ({
  page,
  browser,
  newPerson,
  admin,
}) => {
  test.setTimeout(300_000)
  const [boss, bia, ana] = [await newPerson("Gil", "admin"), await newPerson("Bia"), await newPerson("Ana")]
  const id = randomBytes(4).toString("hex")
  const [robot, maintainer, slug, title] = [`robo-${id}`, `bia-${id}`, `acme-agentes-${id}`, `Caixa ${id}`]
  const bot = `${slug}[bot]`

  const created = await newApp(HOST)
  client = created.client
  const { privateKey, publicKey } = generateKeyPairSync("rsa", { modulusLength: 2048 })
  const pem = privateKey.export({ type: "pkcs1", format: "pem" }).toString()
  await askScm("instalacoes/criar", { client, slug, key: publicKey.export({ format: "jwk" }) })
  const number = randomInt(1_000_000, 9_000_000)
  const install = (change: { suspended?: boolean; repos?: string[] } = {}) =>
    askScm("instalacoes/instalar", {
      id: number,
      client,
      account: "acme",
      suspended: change.suspended ?? false,
      // Bia administra um e só escreve no outro.
      repos: Object.fromEntries(
        (change.repos ?? [REPO, OTHER]).map((repo) => [repo, { [maintainer]: repo === REPO ? "admin" : "write" }])
      ),
    })
  await install()
  const onGitHub = () => askScm<Installed>("instalacoes/situacao", { client })

  await setTeamAccounts(admin, true)
  const team = await admin.send<{ id: string }>("POST", "/api/v1/teams", { name: `Caixa ${id}` })
  const join = (person: Person, role: string) =>
    admin.send("POST", `/api/v1/teams/${team.id}/members`, { email: person.email, role })
  await join(bia, "maintainer")
  await join(ana, "member")
  const accounts = async () =>
    (await bia.api.send<{ items: Account[] }>("GET", `/api/v1/teams/${team.id}/connections`)).items
  const before = await bia.api.send<Account>("POST", `/api/v1/teams/${team.id}/connections`, {
    provider: "github",
    baseUrl: `https://${HOST}`,
    token: `token-${robot}`,
    name: "Robô",
    repositories: { all: false, only: [`${HOST}/${REPO}`] },
  })

  const pageOf = async (person: Person) => {
    const own = await (await browser.newContext()).newPage()
    await signIn(own, person)
    return own
  }
  // A sandbox tem o mesmo nome na barra lateral.
  const teamRow = (own: Page) => own.getByRole("main").getByRole("button", { name: new RegExp(`^Caixa ${id}`) })
  const openTeam = async (own: Page) => {
    await openSection(own, "Times")
    await teamRow(own).click()
  }

  await test.step("quem administra cadastra o App com a chave, que não aparece de novo", async () => {
    const own = await pageOf(boss)
    await openSection(own, "Acesso")
    await own.getByRole("button", { name: "Cadastrar aplicação" }).click()
    const form = own.getByRole("form", { name: "Cadastrar aplicação" })
    await form.getByRole("combobox", { name: "Servidor" }).click()
    await own.getByRole("option", { name: "GitHub (GitHub App)", exact: true }).click()
    await form.getByLabel("Endereço", { exact: true }).fill(`https://${HOST}`)
    await form.getByLabel("Client ID", { exact: true }).fill(client)
    await form.getByLabel("Client secret", { exact: true }).fill(created.secret)
    await form.getByLabel("Chave privada (opcional)").fill(pem)
    await form.getByRole("button", { name: "Salvar" }).click()
    // O nome veio do GitHub: a chave assinou o pedido.
    await expect(own.getByText(slug)).toBeVisible()
    await expect(own.getByText("times podem usar o App instalado")).toBeVisible()
    await own.context().close()
  })

  await signIn(page, ana)
  await ana.createSandbox({ title, repoUrl: `https://${HOST}/${REPO}.git`, teamId: team.id })
  await expectConnected(page, title)
  const terminal = await openSession(page, title, "caixa")
  const readers = async () =>
    (await readsFromScm()).filter((r) => r.repo === REPO).map((r) => r.account)
  await terminal.type("buscar")
  await terminal.expectText("busca concluída")
  expect(await readers()).toContain(robot)

  const own = await pageOf(bia)
  await test.step("a maintainer passa a conta para o App, só no que administra", async () => {
    await approveAs(own, HOST, maintainer)
    await openSection(own, "Contas de código")
    const connect = own.getByRole("form", { name: "Conectar conta" })
    await connect.getByRole("combobox", { name: "Servidor" }).click()
    await own.getByRole("option", { name: "GitHub", exact: true }).click()
    await connect.getByLabel("Endereço").fill(`https://${HOST}`)
    await connect.getByRole("button", { name: "Conectar no GitHub" }).click()
    await approve(own)
    await expect(own.getByText(`Conectado como @${maintainer}`)).toBeVisible()

    await own.goto("/")
    await openTeam(own)
    await own.getByRole("button", { name: "Editar Robô" }).click()
    await own.getByRole("button", { name: "Usar o App instalado" }).click()
    const form = own.getByRole("form", { name: "GitHub App de Robô" })
    await expect(form.getByRole("checkbox", { name: REPO })).toBeChecked()
    await expect(form.getByRole("checkbox", { name: OTHER })).toHaveCount(0)
    await form.getByRole("button", { name: "Usar o App instalado" }).click()
    const dialog = own.getByRole("alertdialog", { name: "Esta conta passa a ser outra?" })
    await expect(dialog).toContainText(bot)
    await dialog.getByRole("button", { name: "Trocar a identidade" }).click()
    await expect(own.getByText("GitHub App instalado")).toBeVisible()
    expect(await accounts()).toMatchObject([{ id: before.id, username: bot, auth: "installation" }])
    // Pela API, quem não administra o repositório também não o inclui.
    const refused = await bia.api.fetch("PUT", `/api/v1/teams/${team.id}/connections/${before.id}/installation`, {
      appId: (await admin.send<{ items: { id: string }[] }>("GET", "/api/v1/code-apps")).items[0].id,
      installationId: number,
      repositories: {
        all: false,
        only: [`${HOST}/${REPO}`, `${HOST}/${OTHER}`],
        previous: { all: false, only: [`${HOST}/${REPO}`] },
      },
    })
    expect(refused.ok(), await refused.text()).toBe(false)
  })

  await test.step("a mesma sandbox segue, agora como o App, e o token não entra nela", async () => {
    const count = (await readers()).length
    await terminal.type("buscar")
    await expect.poll(async () => (await readers()).slice(count)).toContain(bot)
    await terminal.type(`enviar-em envio-${id}`)
    await terminal.expectText("envio concluído")
    const { results } = await ana.api.send<{ results: { id: string }[] }>("GET", "/api/v1/sandboxes")
    await ana.api.send("POST", `/api/v1/sandboxes/${results[0].id}/merge-requests`, {
      sourceBranch: `envio-${id}`,
      targetBranch: "main",
      title: "Envio",
    })
    const { tokens, pulls } = await onGitHub()
    const pull = pulls.find((p) => p.head === `envio-${id}`)
    expect(pull).toMatchObject({ repo: REPO, by: bot })
    expect(pull?.body).toContain("a pedido de Ana")
    // Cada token é de um repositório, e só um deles pode escrever código.
    expect(new Set(tokens.map((t) => t.repo))).toEqual(new Set([REPO]))
    expect(tokens.some((t) => t.permissions.contents === "read" && !t.permissions.pull_requests)).toBe(true)
    expect(tokens.some((t) => t.permissions.contents === "write")).toBe(true)
    await terminal.type(`procurar ${tokens.at(-1)!.value.slice(0, 20)}`)
    await terminal.expectText("procura: nada")
  })

  await test.step("suspensa no GitHub, a conta para, diz por quê e volta quando a maintainer confirma", async () => {
    await install({ suspended: true })
    await terminal.type("buscar")
    await expect.poll(async () => (await accounts())[0].reconnect).toBe("suspended")
    await own.goto("/")
    await own.getByRole("button", { name: "Alertas: 1 conta de código espera você" }).click()
    await own.getByRole("button", { name: /Conta parada/ }).click()
    await teamRow(own).click()
    await expect(own.getByText("A instalação do App foi suspensa.")).toBeVisible()
    await install()
    await own.getByRole("button", { name: "Confirmar a instalação" }).click()
    const form = own.getByRole("form", { name: "GitHub App de Robô" })
    await form.getByRole("button", { name: "Confirmar instalação" }).click()
    await expect(own.getByText("Conta parada.")).toHaveCount(0)
    const count = (await readers()).length
    await terminal.type("buscar")
    await expect.poll(async () => (await readers()).slice(count)).toContain(bot)
  })

  await test.step("tirado o repositório da instalação, só o uso nele para", async () => {
    await install({ repos: [OTHER] })
    await terminal.type("buscar")
    await terminal.expectText("não alcança mais")
    expect((await accounts())[0].reconnect ?? "").toBe("")
    await install()
  })

  await test.step("nem a chave nem os tokens aparecem na API, na auditoria ou nos registros", async () => {
    const seen = await Promise.all([
      admin.fetch("GET", "/api/v1/code-apps").then((r) => r.text()),
      admin.fetch("GET", "/api/v1/audit?_limit=200").then((r) => r.text()),
      bia.api.fetch("GET", `/api/v1/teams/${team.id}/connections`).then((r) => r.text()),
      ...["controlplane", "relay", "egress", "web"].map((s) => logsOf(`${platform.run}-${s}-1`)),
    ])
    expect(seen[0]).toContain(client)
    const { tokens } = await onGitHub()
    const middle = pem.split("\n")[5]
    for (const text of seen) for (const secret of [middle, ...tokens.map((t) => t.value)]) expect(text).not.toContain(secret)
  })

  await test.step("apagar a conta encerra os tokens dela", async () => {
    await own.goto("/")
    await openTeam(own)
    await own.getByRole("button", { name: "Apagar Robô" }).click()
    await own.getByRole("alertdialog").getByRole("button", { name: "Apagar conta" }).click()
    await expect(own.getByRole("button", { name: "Apagar Robô" })).toHaveCount(0)
    await expect.poll(async () => (await onGitHub()).tokens.filter((t) => t.live)).toEqual([])
  })
  await own.context().close()
})

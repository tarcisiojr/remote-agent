import { randomBytes } from "node:crypto"
import type { Page } from "@playwright/test"

import type { Api } from "../../support/api.ts"
import { logsOf } from "../../support/docker.ts"
import { platform, REPO_URL } from "../../support/platform.ts"
import { expect, test, type Person } from "../../support/test.ts"
import { expectConnected, openSession, sandboxAction, signIn } from "../../support/ui.ts"

const REPO = "git.example.com/acme/api"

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

/** Um time com quem cuida dele e um membro, que tem conta de código. */
async function newTeam(admin: Api, maintainer: Person, member: Person, id: string) {
  const name = `Pagamentos ${id}`
  const team = await admin.send<{ id: string }>("POST", "/api/v1/teams", { name })
  await admin.send("POST", `/api/v1/teams/${team.id}/members`, { email: maintainer.email, role: "maintainer" })
  await admin.send("POST", `/api/v1/teams/${team.id}/members`, { email: member.email, role: "member" })
  await member.api.send("POST", "/api/v1/connections", {
    provider: "gitlab",
    token: `token-${id}`,
    name: "Pessoal",
    repositories: { all: true, only: [] },
  })
  return { id: team.id, name }
}

async function setTeamVariables(admin: Api, teamVariables: boolean) {
  const { name, policy } = await admin.send<{ name: string; policy: { sandbox?: object } }>(
    "GET",
    "/api/v1/organization"
  )
  const sandbox = { ...policy.sandbox, teamVariables }
  await admin.send("PUT", "/api/v1/organization", { name, policy: { ...policy, sandbox } })
}

// Um de cada vez: um cenário muda a regra da organização, e o fim a devolve.
test.describe.configure({ mode: "default" })
test.afterEach(({ admin }) => setTeamVariables(admin, true))

test("a variável do time só chega às sandboxes dele, cede à da pessoa e some para quem sai", async ({
  page,
  browser,
  newPerson,
  admin,
}) => {
  test.setTimeout(240_000)
  const [bia, ana] = [await newPerson("Bia"), await newPerson("Ana")]
  const id = randomBytes(4).toString("hex")
  const team = await newTeam(admin, bia, ana, id)
  const [shared, both] = [`CHAVE_${id}`, `TOKEN_${id}`].map((n) => n.toUpperCase())
  const [ofTeam, ofRepo, own] = [`do-time-${id}`, `do-repo-${id}`, `da-ana-${id}`]
  const [teamTitle, ownTitle] = [`Do time ${id}`, `Pessoal ${id}`]

  const maintainers = await (await browser.newContext({ ignoreHTTPSErrors: true })).newPage()
  await test.step("a maintainer guarda uma para todos os repositórios e outra só para um", async () => {
    await signIn(maintainers, bia)
    await openTeam(maintainers, team.name)
    const save = async (name: string, value: string, repo = "") => {
      await maintainers.getByRole("button", { name: "Guardar variável do time" }).click()
      const section = maintainers.getByRole("region", { name: "Variáveis do time" })
      await section.getByLabel("Nome", { exact: true }).fill(name)
      await section.getByLabel("Valor", { exact: true }).fill(value)
      await section.getByLabel("Repositório").fill(repo)
      await section.getByRole("button", { name: "Salvar" }).click()
      await expect(section.getByRole("listitem").filter({ hasText: name })).toBeVisible()
    }
    await save(shared, ofTeam)
    await save(both, ofRepo, REPO_URL)
    await expect(maintainers.getByRole("button", { name: `Editar ${both} em ${REPO}` })).toBeVisible()
  })

  await test.step("a do time chega à sandbox do time, e não à pessoal de um membro", async () => {
    await Promise.all([
      ana.createSandbox({ title: teamTitle, repoUrl: REPO_URL, teamId: team.id }),
      ana.createSandbox({ title: ownTitle, repoUrl: REPO_URL }),
    ])
    await signIn(page, ana)
    await expectConnected(page, ownTitle)
    const personal = await openSession(page, ownTitle, "pessoal")
    await personal.type(`valor ${shared}`)
    await personal.expectText(`${shared} vale []`)
    await personal.type(`procurar ${ofTeam}`)
    await personal.expectText("procura: nada")

    await expectConnected(page, teamTitle)
    const terminal = await openSession(page, teamTitle, "antes")
    await terminal.type(`valor ${shared}`)
    await terminal.expectText(`${shared} vale [${ofTeam}]`)
    await terminal.type(`valor ${both}`)
    await terminal.expectText(`${both} vale [${ofRepo}]`)
  })

  await test.step("a da pessoa vence, e a tela diz por que a do time não foi usada", async () => {
    await openSection(page, "Variáveis de ambiente")
    await page.getByLabel("Nome", { exact: true }).fill(both)
    await page.getByLabel("Valor", { exact: true }).fill(own)
    await page.getByLabel("Repositório").fill(REPO)
    await page.getByRole("button", { name: "Salvar" }).click()
    await expect(page.getByRole("list", { name: "Suas variáveis" })).toContainText(`só em ${REPO}`)

    await sandboxAction(page, teamTitle, "Variáveis")
    const dialog = page.getByRole("dialog", { name: "Variáveis da sandbox" })
    const row = (name: string) => dialog.getByRole("listitem").filter({ hasText: name })
    await expect(row(shared)).toContainText("Do time, em todos os repositórios")
    await expect(row(both)).toContainText("Sua, só neste repositório")
    await expect(row(both)).toContainText("A do time deste repositório não foi usada: a sua vence a do time.")
    await page.keyboard.press("Escape")

    const terminal = await openSession(page, teamTitle, "depois")
    await terminal.type(`valor ${both}`)
    await terminal.expectText(`${both} vale [${own}]`)
  })

  await test.step("o membro vê os nomes, e não troca nem lê um valor", async () => {
    await openTeam(page, team.name)
    const section = page.getByRole("region", { name: "Variáveis do time" })
    await expect(section.getByText(shared)).toBeVisible()
    await expect(section.getByRole("button")).toHaveCount(0)
    const path = `/api/v1/teams/${team.id}/variables`
    expect((await ana.api.fetch("PUT", path, { name: shared, value: "x" })).status()).toBe(404)
    const seen = await Promise.all([
      ...[ana.api, bia.api].map((api) => api.fetch("GET", path).then((r) => r.text())),
      ana.api.fetch("GET", "/api/v1/variables").then((r) => r.text()),
      admin.fetch("GET", "/api/v1/audit?_limit=200").then((r) => r.text()),
      ...["controlplane", "relay", "egress"].map((s) => logsOf(`${platform.run}-${s}-1`)),
    ])
    expect(seen[0]).toContain(shared)
    expect(seen[3]).toContain("team.variable_put")
    for (const text of seen) for (const value of [ofTeam, ofRepo, own]) expect(text).not.toContain(value)
  })

  await test.step("fora do time, as sessões novas abrem sem ela", async () => {
    await maintainers.getByRole("button", { name: /^Tirar Ana/ }).click()
    await maintainers.getByRole("alertdialog").getByRole("button", { name: /^Tirar/ }).click()
    await expect(maintainers.getByText(ana.email)).toHaveCount(0)
    const terminal = await openSession(page, teamTitle, "fora")
    await terminal.type(`valor ${shared}`)
    await terminal.expectText(`${shared} vale []`)
    // A própria continua.
    await terminal.type(`valor ${both}`)
    await terminal.expectText(`${both} vale [${own}]`)
  })
  await maintainers.context().close()
})

test("a organização desliga as variáveis de time, e as sessões novas abrem sem elas", async ({
  page,
  browser,
  newPerson,
  admin,
}) => {
  const [boss, bia, ana] = [await newPerson("Gil", "admin"), await newPerson("Bia"), await newPerson("Ana")]
  const id = randomBytes(4).toString("hex")
  const team = await newTeam(admin, bia, ana, id)
  const [name, value, title] = [`CHAVE_${id}`.toUpperCase(), `do-time-${id}`, `Do time ${id}`]
  await bia.api.send("PUT", `/api/v1/teams/${team.id}/variables`, { name, value })
  await ana.createSandbox({ title, repoUrl: REPO_URL, teamId: team.id })
  await signIn(page, ana)
  await expectConnected(page, title)
  const before = await openSession(page, title, "antes")
  await before.type(`valor ${name}`)
  await before.expectText(`${name} vale [${value}]`)

  await test.step("quem administra proíbe em Segurança", async () => {
    const bosses = await (await browser.newContext({ ignoreHTTPSErrors: true })).newPage()
    await signIn(bosses, boss)
    await openSection(bosses, "Segurança")
    await bosses.getByRole("combobox", { name: "Variáveis de time" }).click()
    await bosses.getByRole("option", { name: "Proibido" }).click()
    const rule = bosses.getByRole("listitem").filter({ has: bosses.getByText("Variáveis de time", { exact: true }) })
    await expect(rule).toContainText("Definido pela organização")
    await bosses.context().close()
  })

  await test.step("a sessão aberta continua com o valor, e a nova abre sem ele", async () => {
    await before.type(`valor ${name}`)
    await before.expectText(`${name} vale [${value}]eco>`)
    const after = await openSession(page, title, "depois")
    await after.type(`valor ${name}`)
    await after.expectText(`${name} vale []`)
    await sandboxAction(page, title, "Variáveis")
    await expect(page.getByRole("dialog").getByText("desligadas nas regras de segurança")).toBeVisible()
    await page.keyboard.press("Escape")
  })

  await test.step("quem cuida ainda apaga, e não guarda outra", async () => {
    const refused = await bia.api.fetch("PUT", `/api/v1/teams/${team.id}/variables`, { name: "OUTRA", value: "x" })
    expect(refused.status()).toBe(409)
    const { items } = await bia.api.send<{ items: { id: string }[] }>("GET", `/api/v1/teams/${team.id}/variables`)
    await bia.api.send("DELETE", `/api/v1/teams/${team.id}/variables/${items[0].id}`)
    expect(await bia.api.send("GET", `/api/v1/teams/${team.id}/variables`)).toMatchObject({ items: [] })
  })
})

import { randomBytes } from "node:crypto"
import type { Page } from "@playwright/test"

import type { Api } from "../../support/api.ts"
import { REPO_URL } from "../../support/platform.ts"
import { expect, test } from "../../support/test.ts"
import { expectConnected, openSession, signIn } from "../../support/ui.ts"

const TITLE = "API da acme"
const OPEN_BRANCH = "Os agentes podem publicar direto no branch padrão, sem revisão."

async function openSecurity(page: Page) {
  await page.getByRole("button", { name: "Configurações" }).click()
  await page
    .getByRole("navigation", { name: "Seções das configurações" })
    .getByRole("button", { name: "Segurança", exact: true })
    .click()
}

/** A linha de uma regra: o valor, e de quem ele é. */
const rule = (page: Page, label: string) =>
  page.getByRole("listitem").filter({ has: page.getByText(label, { exact: true }) })

async function choose(page: Page, field: string, option: string) {
  await page.getByRole("combobox", { name: field }).click()
  await page.getByRole("option", { name: option }).click()
}

async function setBranchRule(admin: Api, git: object) {
  const { name, policy } = await admin.send<{ name: string; policy: object }>("GET", "/api/v1/organization")
  await admin.send("PUT", "/api/v1/organization", { name, policy: { ...policy, git } })
}

// Um de cada vez: mudam as regras da organização, e o fim as devolve ao padrão.
test.describe.configure({ mode: "default" })
test.afterEach(({ admin }) => setBranchRule(admin, {}))

test("o administrador protege o branch padrão, e o agente lê o motivo da recusa", async ({
  page,
  browser,
  newPerson,
  admin,
}) => {
  const [boss, ana] = [await newPerson("Gil", "admin"), await newPerson("Ana")]
  await setBranchRule(admin, { protectDefault: "off" })
  await ana.api.send("POST", "/api/v1/connections", {
    provider: "gitlab",
    token: `token-ana-${randomBytes(4).toString("hex")}`,
    name: "Pessoal",
    repositories: { all: true, only: [] },
  })
  await ana.createSandbox({ title: TITLE, repoUrl: REPO_URL })
  await signIn(page, ana)
  await expectConnected(page, TITLE)
  const terminal = await openSession(page, TITLE, "envio")

  const bosses = await (await browser.newContext({ ignoreHTTPSErrors: true })).newPage()
  await test.step("a tela avisa que está aberto, e protege na hora", async () => {
    await signIn(bosses, boss)
    await openSecurity(bosses)
    await expect(bosses.getByText("Mais aberto do que numa instalação nova")).toBeVisible()
    await expect(bosses.getByText(OPEN_BRANCH)).toBeVisible()
    await expect(rule(bosses, "Proteger o branch padrão")).toContainText("Definido pela organização")
    await choose(bosses, "Proteger o branch padrão", "Padrão (em todas as sandboxes)")
    await expect(rule(bosses, "Proteger o branch padrão")).toContainText("Padrão da plataforma")
    // Só o motivo desta regra: outras da organização podem estar abertas.
    await expect(bosses.getByText(OPEN_BRANCH)).toHaveCount(0)
  })

  await test.step("o push em main é recusado com o motivo, e em outro branch passa", async () => {
    await terminal.type("enviar-em main")
    await terminal.expectText("não deixa publicar direto em main")
    await terminal.type(`enviar-em ajuste-${randomBytes(4).toString("hex")}`)
    await terminal.expectText("envio concluído")
  })

  await test.step("afrouxar pede confirmação, e a auditoria guarda", async () => {
    await choose(bosses, "Proteger o branch padrão", "Desligado")
    const dialog = bosses.getByRole("alertdialog")
    await expect(dialog).toContainText("sem revisão")
    await dialog.getByRole("button", { name: "Deixar mais aberta" }).click()
    await expect(rule(bosses, "Proteger o branch padrão")).toContainText("Definido pela organização")
    expect(await admin.fetch("GET", "/api/v1/audit?_limit=200").then((r) => r.text())).toContain(
      "git.protectDefault de herdado para off (afrouxou)"
    )
  })
  await bosses.context().close()
})

test("o administrador proíbe o preview num time, e o membro vê de quem é a regra", async ({
  page,
  browser,
  newPerson,
  admin,
}) => {
  const [boss, ana] = [await newPerson("Gil", "admin"), await newPerson("Ana")]
  const name = `Pagamentos ${randomBytes(4).toString("hex")}`
  const team = await admin.send<{ id: string }>("POST", "/api/v1/teams", { name })
  await admin.send("POST", `/api/v1/teams/${team.id}/members`, { email: ana.email, role: "member" })
  const inTeam = await ana.createSandbox({ title: TITLE, teamId: team.id })
  const openPort = () => ana.api.fetch("POST", `/api/v1/sandboxes/${inTeam.id}/previews`, { port: 8080 })
  expect((await openPort()).ok()).toBe(true)

  await test.step("o administrador proíbe só naquele time", async () => {
    const bosses = await (await browser.newContext({ ignoreHTTPSErrors: true })).newPage()
    await signIn(bosses, boss)
    await openSecurity(bosses)
    await choose(bosses, "Regras de", name)
    await choose(bosses, "Preview", "Proibido")
    await expect(rule(bosses, "Preview")).toContainText("Definido pelo time")
    await bosses.context().close()
  })

  await test.step("o membro lê a regra, sem poder mudá-la", async () => {
    await signIn(page, ana)
    await openSecurity(page)
    await expect(rule(page, "Preview")).toContainText("Proibido")
    await expect(rule(page, "Preview")).toContainText("Definido pelo time")
    await expect(page.getByRole("combobox", { name: "Preview" })).toHaveCount(0)
  })

  await test.step("abrir a porta é recusado", async () => {
    const refused = await openPort()
    expect(refused.status()).toBe(403)
    expect(await refused.text()).toContain("preview_not_allowed")
  })
})

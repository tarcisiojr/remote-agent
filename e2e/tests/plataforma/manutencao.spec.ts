import type { Page } from "@playwright/test"

import { REPO_URL } from "../../support/platform.ts"
import { readsFromScm } from "../../support/scm.ts"
import { expect, test } from "../../support/test.ts"
import { expectConnected, signIn } from "../../support/ui.ts"

const TRIAL_MS = 150_000

/** Uma versão que só muda os comandos do teste. */
const withChecks = (...checks: string[]) =>
  JSON.stringify({ name: "Com teste", customizations: { "remote-agents": { checks } } }, null, 2)

async function save(page: Page, content: string) {
  await page.getByLabel("devcontainer.json", { exact: true }).fill(content)
  await page.getByRole("button", { name: "Salvar versão" }).click()
}

test("a versão só vale depois de passar no teste, e a que falha diz por quê", async ({ page, admin, newPerson }) => {
  test.setTimeout(480_000)
  const boss = await newPerson("Rui", "admin")
  await boss.api.send("POST", "/api/v1/connections", {
    provider: "gitlab",
    token: "token-rui",
    name: "Pessoal",
    repositories: { all: true, only: [] },
  })
  const { results } = await admin.send<{ results: { id: string; source: string }[] }>("GET", "/api/v1/blueprints?_limit=200")
  const original = results.find((b) => b.source === "builtin")!
  const blueprint = await boss.api.send<{ id: string; name: string }>("POST", `/api/v1/blueprints/${original.id}/duplicate`)

  await signIn(page, boss)
  await page.getByRole("button", { name: "Configurações" }).click()
  await page
    .getByRole("navigation", { name: "Seções das configurações" })
    .getByRole("button", { name: "Blueprints", exact: true })
    .click()
  await page.getByRole("button", { name: `Abrir blueprint ${blueprint.name}`, exact: true }).click()

  await test.step("a pessoa liga o teste e escolhe o repositório, com a conta dela", async () => {
    await page.getByRole("switch", { name: "Testar antes de publicar" }).click()
    await page.getByLabel("Repositório do teste (opcional)").fill(REPO_URL)
    await expect(page.getByLabel("Conta de código")).toContainText("Pessoal")
    await page.getByRole("button", { name: "Salvar repositório" }).click()
    await expect(page.getByText("Repositório do teste salvo")).toBeVisible()
  })

  await test.step("a versão que passa vale, e o teste leu o repositório com a conta", async () => {
    await save(page, withChecks("test -f LEIAME.md"))
    await expect(page.getByText(/Testando a versão \d+|aguarda uma vaga/)).toBeVisible()
    await expect(page.getByText(/^Versão \d+ em vigor\./)).toBeVisible({ timeout: TRIAL_MS })
    await expect(page.getByText("Passou no teste")).toBeVisible()
    expect(await readsFromScm()).toContainEqual({ repo: "acme/api", account: "rui" })
  })
  const current = Number((await page.getByText(/^Versão \d+ em vigor\./).textContent())!.match(/\d+/)![0])

  await test.step("a que falha não vale: a tela diz por quê e mostra a saída", async () => {
    await save(page, withChecks("test -f LEIAME.md", "echo faltou-o-modulo; exit 3"))
    const alert = page.getByRole("alert").filter({ hasText: "não passou no teste" })
    await expect(alert).toContainText("terminou com o código 3", { timeout: TRIAL_MS })
    await expect(alert).toContainText(`A versão ${current} continua valendo.`)
    await expect(page.getByText(`Versão ${current} em vigor.`)).toBeVisible()
    await alert.getByRole("button", { name: /^Ver a saída/ }).focus()
    await page.keyboard.press("Enter")
    await expect(page.getByLabel(`Saída do teste da versão ${current + 1}`, { exact: true })).toContainText("faltou-o-modulo")
  })

  await test.step("uma sandbox nova usa a versão que vale", async () => {
    await boss.api.send("POST", "/api/v1/sandboxes", { title: "Depois da falha", blueprint: blueprint.id })
    await expectConnected(page, "Depois da falha")
  })

  await test.step("corrigida, ela passa a valer, e nenhuma sandbox de teste sobra", async () => {
    await save(page, withChecks("test -f LEIAME.md", "true"))
    await expect(page.getByText(`Versão ${current + 2} em vigor.`)).toBeVisible({ timeout: TRIAL_MS })
    const trials = () => admin.fetch("GET", "/api/v1/audit?_limit=200").then((r) => r.json() as Promise<{ results: { action: string; target: string; detail: string }[] }>)
    await expect
      .poll(async () => {
        const { results: entries } = await trials()
        const opened = entries.filter((e) => e.action === "sandbox.create" && e.detail.includes(`teste do blueprint=${blueprint.id}`))
        const deleted = new Set(entries.filter((e) => e.action === "sandbox.delete").map((e) => e.target))
        return opened.length === 3 && opened.every((e) => deleted.has(e.target))
      })
      .toBe(true)
  })
})

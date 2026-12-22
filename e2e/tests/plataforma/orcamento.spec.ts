import type { Page } from "@playwright/test"

import { expect, test, type Person } from "../../support/test.ts"

const UNIT = 1_000_000

/** Abre Configurações > Uso como a pessoa. */
async function openUsage(page: Page, person: Person) {
  await page.context().clearCookies()
  await page.context().addCookies((await person.api.http.storageState()).cookies)
  await page.goto("/")
  await page.getByRole("button", { name: "Configurações" }).click()
  const nav = page.getByRole("navigation", { name: "Seções das configurações" })
  await nav.getByRole("button", { name: "Uso", exact: true }).click()
  await expect(page.getByRole("heading", { name: "Uso", exact: true })).toBeVisible()
}

test.afterEach(async ({ admin }) => {
  await admin.send("DELETE", "/api/v1/budgets/price")
})

test("a administração dá preço e orçamento, e cada um vê o que lhe cabe", async ({ page, admin, newPerson }) => {
  const [boss, ana, leo] = [await newPerson("Chefe", "admin"), await newPerson("Ana"), await newPerson("Leo")]
  const name = `Verba ${ana.email.slice(4, 12)}`
  const team = await admin.send<{ id: string }>("POST", "/api/v1/teams", { name })
  await admin.send("POST", `/api/v1/teams/${team.id}/members`, { email: ana.email, role: "member" })
  await admin.send("POST", `/api/v1/teams/${team.id}/members`, { email: leo.email, role: "maintainer" })
  const { id } = await ana.createSandbox({ title: "Medida", teamId: team.id })

  // Caro de propósito: em segundos, a sandbox passa do orçamento.
  await openUsage(page, boss)
  await page.getByRole("button", { name: "Definir preço" }).click()
  await page.getByLabel("Moeda").fill("créditos")
  await page.getByLabel("Preço da vCPU·h").fill("1.000.000")
  await page.getByRole("button", { name: "Salvar preço" }).click()
  await expect(page.getByText("1.000.000,00 por vCPU·h e 0,00 por GB·h, em créditos")).toBeVisible()
  await expect(page.getByText("Custo estimado", { exact: true })).toBeVisible()

  await page.getByRole("button", { name: `Definir orçamento de ${name}` }).click()
  await page.getByLabel("Orçamento mensal, em créditos").fill("0,50")
  await page.keyboard.press("Enter")
  const row = page.getByRole("list", { name: "Orçamento por time" }).getByRole("listitem").filter({ hasText: name })
  await expect(row.getByText(/Orçamento atingido: \d+%/)).toBeVisible()

  // O maintainer vê o do time; o membro, não. Nenhum dos dois o muda.
  const budget = `/api/v1/teams/${team.id}/budget`
  await openUsage(page, leo)
  await page.getByRole("combobox", { name: "Uso de" }).click()
  await page.getByRole("option", { name }).click()
  await expect(page.getByRole("heading", { name: /^Orçamento de / })).toBeVisible()
  await expect(page.getByText(/Passou .* créditos do valor/)).toBeVisible()
  await expect(page.getByText("Preço e orçamentos")).toBeHidden()
  expect((await ana.api.fetch("GET", budget)).status()).toBe(404)
  expect((await leo.api.fetch("PUT", budget, { amount: 900 * UNIT })).status()).toBe(404)

  // A dona vê o custo da sandbox no menu; o maintainer e a administração, não.
  await openUsage(page, ana)
  await expect(page.getByText(/^[\d.]+,\d{2} créditos$/)).toBeVisible()
  await page.getByRole("button", { name: "Ações de Medida" }).click()
  await expect(page.getByText(/^Custou [\d.]+,\d{2} créditos até agora$/)).toBeVisible()
  for (const person of [leo, boss]) {
    expect((await person.api.fetch("GET", `/api/v1/sandboxes/${id}/cost`)).status()).toBe(404)
  }

  // O orçamento estourado não impede nada.
  await ana.api.send("POST", `/api/v1/sandboxes/${id}/suspend`)
  await expect.poll(async () => (await ana.api.sandbox(id)).state, { timeout: 60_000 }).toBe("suspended")
  await ana.api.send("POST", `/api/v1/sandboxes/${id}/resume`)
  await expect.poll(async () => (await ana.api.sandbox(id)).state, { timeout: 60_000 }).toBe("running")

  // Sem preço, o custo some.
  await admin.send("DELETE", "/api/v1/budgets/price")
  await openUsage(page, ana)
  await expect(page.getByText("Processador", { exact: true })).toBeVisible()
  await expect(page.getByText("Custo estimado")).toBeHidden()
})

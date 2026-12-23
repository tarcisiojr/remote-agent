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

  await page.getByRole("button", { name: `Definir orçamento e limite de ${name}` }).click()
  await page.getByLabel("Orçamento mensal, em créditos").fill("0,50")
  await page.keyboard.press("Enter")
  const row = page.getByRole("list", { name: /^Orçamentos de / }).getByRole("listitem").filter({ hasText: name })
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

  // Sem a opção de impedir, o orçamento estourado não muda nada.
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

/** Abre o formulário de sandbox nova, no time. */
async function openNew(page: Page, team: string) {
  await page.getByRole("button", { name: "Nova sandbox" }).click()
  const form = page.getByRole("dialog", { name: "Nova sandbox" })
  await form.getByRole("combobox", { name: "Quem vê" }).click()
  await page.getByRole("option", { name: `Time ${team}` }).click()
  return form
}

const suspended = async (person: Person, id: string) => {
  await person.api.send("POST", `/api/v1/sandboxes/${id}/suspend`)
  await expect.poll(async () => (await person.api.sandbox(id)).state, { timeout: 60_000 }).toBe("suspended")
}

test("o orçamento que impede barra o que é novo, deixa retomar e solta ao aumentar", async ({ page, admin, newPerson }) => {
  const [boss, ana] = [await newPerson("Chefe", "admin"), await newPerson("Ana")]
  const name = `Bloqueio ${ana.email.slice(4, 12)}`
  const team = await admin.send<{ id: string }>("POST", "/api/v1/teams", { name })
  await admin.send("POST", `/api/v1/teams/${team.id}/members`, { email: ana.email, role: "member" })
  const { id } = await ana.createSandbox({ title: "Presa", teamId: team.id })
  await admin.send("PUT", "/api/v1/budgets/price", {
    currency: "créditos", cpuHour: 1_000_000 * UNIT, gbHour: 0, timeZone: "America/Sao_Paulo", confirmCurrency: true,
  })

  await openUsage(page, boss)
  await page.getByRole("button", { name: `Definir orçamento e limite de ${name}` }).click()
  await page.getByLabel("Orçamento mensal, em créditos").fill("0,50")
  await page.getByRole("checkbox", { name: "Impedir novas sandboxes ao atingir o orçamento" }).click()
  await page.getByRole("button", { name: "Salvar", exact: true }).click()
  const row = page.getByRole("list", { name: /^Orçamentos de / }).getByRole("listitem").filter({ hasText: name })
  await expect(row.getByText(/Novas sandboxes esperam até 1º de /)).toBeVisible()
  expect((await ana.api.sandbox(id)).state).toBe("running") // o que está ligado continua

  // Ana sabe antes de criar, e a criação é recusada.
  await openUsage(page, ana)
  await page.goto("/")
  const form = await openNew(page, name)
  await expect(form.getByText(/Este time atingiu o orçamento de .* Novas sandboxes voltam em 1º de /)).toBeVisible()
  await form.getByRole("button", { name: "Criar sandbox" }).click()
  await expect(page.getByText("Não foi possível criar a sandbox")).toBeVisible()
  await page.keyboard.press("Escape")

  // Retomar continua possível, para salvar o trabalho.
  await suspended(ana, id)
  await page.getByRole("button", { name: "Ações de Presa" }).click()
  await page.getByRole("menuitem", { name: "Retomar" }).click()
  await expect(page.getByText(/^Retomada\. O time já passou do orçamento de /)).toBeVisible()
  await expect.poll(async () => (await ana.api.sandbox(id)).state, { timeout: 60_000 }).toBe("running")

  // Com mais verba, volta a criar na hora.
  await admin.send("PUT", `/api/v1/teams/${team.id}/budget`, { amount: 900_000_000 * UNIT })
  await ana.createSandbox({ title: "Liberada", teamId: team.id })
})

test("o limite de ligadas do time vale para todos nele, ao criar e ao retomar", async ({ page, admin, newPerson }) => {
  const [boss, ana, leo] = [await newPerson("Chefe", "admin"), await newPerson("Ana"), await newPerson("Leo")]
  const name = `Quota ${ana.email.slice(4, 12)}`
  const team = await admin.send<{ id: string }>("POST", "/api/v1/teams", { name })
  for (const { email } of [ana, leo]) {
    await admin.send("POST", `/api/v1/teams/${team.id}/members`, { email, role: "member" })
  }
  const { id } = await ana.createSandbox({ title: "Primeira", teamId: team.id })

  await openUsage(page, boss)
  await page.getByRole("button", { name: new RegExp(`^Definir .*limite de ${name}$`) }).click()
  await page.getByLabel("Limite de sandboxes ligadas").fill("1")
  await page.keyboard.press("Enter")
  await expect(page.getByRole("listitem").filter({ hasText: name }).getByText("1 de 1 ligada: limite atingido")).toBeVisible()

  // Leo não tem nenhuma para suspender; Ana suspende a sua e abre a vaga.
  await openUsage(page, leo)
  await page.goto("/")
  let form = await openNew(page, name)
  await form.getByRole("button", { name: "Criar sandbox" }).click()
  await expect(form.getByText("O time está no limite de sandboxes ligadas")).toBeVisible()
  await expect(form.getByText(/Espere alguém liberar uma vaga/)).toBeVisible()

  await openUsage(page, ana)
  await page.goto("/")
  form = await openNew(page, name)
  await form.getByLabel("Do que se trata").fill("Segunda")
  await form.getByRole("button", { name: "Criar sandbox" }).click()
  await form.getByRole("button", { name: "Suspender Primeira e continuar" }).click()
  await expect(form).toBeHidden()
  await expect.poll(async () => (await ana.api.sandbox(id)).state, { timeout: 60_000 }).toBe("suspended")
  const refused = await ana.api.fetch("POST", `/api/v1/sandboxes/${id}/resume`)
  expect(refused.status()).toBe(409)
  expect((await refused.json()).error.code).toBe("team_running_limit")
})

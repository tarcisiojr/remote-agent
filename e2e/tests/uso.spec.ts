import type { Page } from "@playwright/test"

import { expect, test, type Person } from "../support/test.ts"

interface Usage {
  totals: { runSeconds: number; cpuSeconds: number; memoryMbSeconds: number; sessions: { total: number } }
}

const usageOf = (person: Person) => person.api.send<Usage>("GET", "/api/v1/usage")

/** Abre o próprio uso como a pessoa, na largura que a página tiver. */
async function openUsage(page: Page, person: Person) {
  await page.context().clearCookies()
  await page.context().addCookies((await person.api.http.storageState()).cookies)
  await page.goto("/")
  const settings = page.getByRole("button", { name: "Configurações" })
  const sidebar = page.locator('[data-slot="sidebar-trigger"]')
  await expect(sidebar).toBeVisible() // antes de a página montar, a barra aberta pareceria fechada
  if (!(await settings.isVisible())) await sidebar.click()
  await settings.click()
  const nav = page.getByRole("navigation", { name: "Seções das configurações" })
  const select = page.getByRole("combobox", { name: "Seção das configurações" })
  await expect(nav.or(select).first()).toBeVisible()
  if (await nav.isVisible()) {
    await nav.getByRole("button", { name: "Uso", exact: true }).click()
  } else {
    await select.click()
    await page.getByRole("option", { name: "Uso", exact: true }).click()
  }
  await expect(page.getByRole("heading", { name: "Uso", exact: true })).toBeVisible()
}

test("cada pessoa vê só o próprio uso, que para de contar com a sandbox suspensa", async ({ page, newPerson }) => {
  const [ana, bia] = [await newPerson("Ana"), await newPerson("Bia")]
  const started = Date.now()
  const { id } = await ana.createSandbox({ title: "Medida" })
  await ana.api.send("POST", `/api/v1/sandboxes/${id}/sessions`, { name: "conversa" })
  await page.waitForTimeout(3_000)
  await ana.api.send("POST", `/api/v1/sandboxes/${id}/suspend`)
  await expect.poll(async () => (await ana.api.sandbox(id)).state, { timeout: 60_000 }).toBe("suspended")
  const elapsed = (Date.now() - started) / 1000

  const { totals } = await usageOf(ana)
  expect(totals.sessions.total).toBe(1)
  expect(totals.runSeconds).toBeGreaterThanOrEqual(3)
  expect(totals.runSeconds).toBeLessThanOrEqual(Math.ceil(elapsed))
  expect(totals.cpuSeconds).toBeGreaterThan(0)
  expect(totals.memoryMbSeconds).toBeGreaterThan(0)
  // Suspensa, o tempo dela não anda.
  await page.waitForTimeout(2_000)
  expect((await usageOf(ana)).totals).toEqual(totals)

  await openUsage(page, ana)
  await expect(page.getByText("1 com Eco")).toBeVisible()
  await expect(page.getByRole("slider", { name: "vCPU·h por dia" })).toBeVisible()
  // Só há um alcance: o dela.
  await expect(page.getByRole("combobox", { name: "Uso de" })).toBeHidden()

  await openUsage(page, bia)
  await expect(page.getByText("Nenhum uso neste período.").last()).toBeVisible()
  expect((await bia.api.fetch("GET", "/api/v1/usage?scope=organization")).status()).toBe(403)

  // No celular tudo cabe na largura, e 90 dias viram semanas.
  await page.setViewportSize({ width: 390, height: 844 })
  await openUsage(page, ana)
  await page.getByRole("combobox", { name: "Período" }).click()
  await page.getByRole("option", { name: "Últimos 90 dias" }).click()
  await expect(page.getByText("Por semana")).toBeVisible()
  expect(await page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth)).toBeLessThanOrEqual(0)
})

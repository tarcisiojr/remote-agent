import { randomBytes } from "node:crypto"
import { readFile } from "node:fs/promises"
import type { Page } from "@playwright/test"

import { expect, test, type Person } from "../../support/test.ts"

interface Totals {
  activePeople: number
  runSeconds: number
  sessions: { total: number }
}
interface Report {
  totals: Totals
  teams: ({ kind: string; name?: string } & Totals)[]
}

async function openUsage(page: Page, person: Person) {
  await page.context().clearCookies()
  await page.context().addCookies((await person.api.http.storageState()).cookies)
  await page.goto("/")
  await page.getByRole("button", { name: "Configurações" }).click()
  await page
    .getByRole("navigation", { name: "Seções das configurações" })
    .getByRole("button", { name: "Uso", exact: true })
    .click()
}

// Compara diferenças: os outros cenários também deixam uso na organização. Fica
// aqui, e não com eles, para nenhum mudar os totais no meio da conta.
test("o uso de um time fica com quem cuida dele, e continua contando depois que ele é apagado", async ({
  page,
  admin,
  newPerson,
}) => {
  const [boss, bia, ana] = [await newPerson("Gil", "admin"), await newPerson("Bia"), await newPerson("Ana")]
  const name = `=Dados ${randomBytes(4).toString("hex")}`
  const team = await admin.send<{ id: string }>("POST", "/api/v1/teams", { name })
  await admin.send("POST", `/api/v1/teams/${team.id}/members`, { email: bia.email, role: "maintainer" })
  await admin.send("POST", `/api/v1/teams/${team.id}/members`, { email: ana.email, role: "member" })
  const ofOrganization = () => admin.send<Report>("GET", "/api/v1/usage?scope=organization")
  const ofDeleted = (r: Report) => r.teams.find((t) => t.kind === "deleted")?.runSeconds ?? 0
  const ofTeam = `/api/v1/usage?scope=team&teamId=${team.id}`

  const { id } = await ana.createSandbox({ title: "Do time", teamId: team.id })
  await ana.api.send("POST", `/api/v1/sandboxes/${id}/sessions`, { name: "conversa" })
  await page.waitForTimeout(3_000)
  await ana.api.send("DELETE", `/api/v1/sandboxes/${id}`)
  await expect.poll(async () => (await ana.api.fetch("GET", `/api/v1/sandboxes/${id}`)).status(), { timeout: 60_000 }).toBe(404)

  await test.step("quem cuida do time vê o total dele, e só ele; o membro não vê", async () => {
    await openUsage(page, bia)
    await page.getByRole("combobox", { name: "Uso de" }).click()
    await expect(page.getByRole("option")).toHaveText(["Meu uso", name])
    await page.getByRole("option", { name }).click()
    await expect(page.getByText("1 com Eco")).toBeVisible()
    await expect(page.getByRole("definition").first()).toHaveText("1")
    expect((await ana.api.fetch("GET", ofTeam)).status()).toBe(404)
    expect((await bia.api.fetch("GET", "/api/v1/usage?scope=organization")).status()).toBe(403)
  })

  await test.step("o administrador acha o time e baixa o CSV, sem o nome virar fórmula", async () => {
    await openUsage(page, boss)
    const row = page.getByRole("table", { name: "Uso por time" }).getByRole("row", { name: new RegExp(name) })
    await expect(row).toBeVisible()
    const [download] = await Promise.all([
      page.waitForEvent("download"),
      page.getByRole("button", { name: "Exportar CSV" }).click(),
    ])
    expect(download.suggestedFilename()).toMatch(/^uso_[\d-]+_[\d-]+\.csv$/)
    const csv = await readFile(await download.path(), "utf8")
    expect(csv).toContain(`\n"'${name}",`)
    for (const person of [ana, bia]) expect(csv).not.toContain(person.email)
    const { results } = await admin.send<{ results: { action: string; actor: string }[] }>("GET", "/api/v1/audit")
    expect(results.some((e) => e.action === "usage.export" && e.actor.includes(boss.name))).toBe(true)
  })

  await test.step("apagar o time leva o uso dele para os times apagados", async () => {
    const { totals } = await admin.send<{ totals: Totals }>("GET", ofTeam)
    expect(totals).toMatchObject({ activePeople: 1, sessions: { total: 1 } })
    expect(totals.runSeconds).toBeGreaterThanOrEqual(3)
    const before = await ofOrganization()
    await admin.send("DELETE", `/api/v1/teams/${team.id}`)
    const after = await ofOrganization()
    expect(after.teams.some((t) => t.name === name)).toBe(false)
    expect(Math.abs(ofDeleted(after) - ofDeleted(before) - totals.runSeconds)).toBeLessThanOrEqual(1)
    expect(after.totals.runSeconds).toBeGreaterThanOrEqual(before.totals.runSeconds)
    await openUsage(page, boss)
    await expect(page.getByRole("rowheader", { name: "Times apagados" })).toBeVisible()
  })
})

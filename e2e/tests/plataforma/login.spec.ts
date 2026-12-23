import type { Page } from "@playwright/test"

import type { Api } from "../../support/api.ts"
import { ageLogins } from "../../support/logins.ts"
import { expect, test } from "../../support/test.ts"
import { signIn } from "../../support/ui.ts"

const HOUR = 60

async function setLoginRule(admin: Api, login: object) {
  const { name, policy } = await admin.send<{ name: string; policy: object }>("GET", "/api/v1/organization")
  await admin.send("PUT", "/api/v1/organization", { name, policy: { ...policy, login } })
}

async function choose(page: Page, field: string, option: string) {
  await page.getByRole("combobox", { name: field }).click()
  await page.getByRole("option", { name: option, exact: true }).click()
}

test.afterEach(({ admin }) => setLoginRule(admin, {}))

// Os prazos escolhidos são de horas: os logins do próprio teste, novos, não vencem com eles.
test("diminuir a validade ou o tempo sem uso encerra também os logins já abertos", async ({
  page,
  browser,
  newPerson,
}) => {
  const [boss, ana] = [await newPerson("Gil", "admin"), await newPerson("Ana")]
  const inside = page.getByRole("button", { name: "Nova sandbox" })
  await signIn(page, ana)
  await expect(inside).toBeVisible()
  const bosses = await (await browser.newContext({ ignoreHTTPSErrors: true })).newPage()
  await signIn(bosses, boss)
  await bosses.getByRole("button", { name: "Configurações" }).click()
  await bosses
    .getByRole("navigation", { name: "Seções das configurações" })
    .getByRole("button", { name: "Segurança", exact: true })
    .click()

  await test.step("a validade", async () => {
    await ageLogins(ana.email, "started", 5 * HOUR)
    await page.reload()
    await expect(inside).toBeVisible()
    await choose(bosses, "Validade do login", "4 horas")
    await expect(page.getByText("Seu login acabou")).toBeVisible()
  })

  await test.step("o tempo sem uso", async () => {
    await signIn(page, ana)
    await expect(inside).toBeVisible()
    await ageLogins(ana.email, "used", 3 * HOUR)
    // A tela consulta sozinha o tempo todo, e isso não conta como uso.
    await choose(bosses, "Tempo sem uso", "Até 2 horas")
    await expect(page.getByText("Seu login acabou")).toBeVisible()
  })
})

import type { Page } from "@playwright/test"

import { newLoginProvider } from "../../support/identidade.ts"
import { expect, test } from "../../support/test.ts"

interface Member {
  userId: string
  email: string
  role: string
  fromGroup: boolean
  fixed: boolean
}

async function openSection(page: Page, name: string) {
  await page.getByRole("button", { name: "Configurações" }).click()
  const sections = page.getByRole("navigation", { name: "Seções das configurações" })
  await sections.getByRole("button", { name, exact: true }).click()
}

test("o grupo do provedor de login dá e tira o time, e quem foi incluído à mão continua", async ({ page, browser, admin, newPerson }) => {
  const boss = await newPerson("Gil", "admin")
  const provider = await newLoginProvider(admin)
  const teamName = `Grupos ${provider.name}`
  const team = await admin.send<{ id: string }>("POST", "/api/v1/teams", { name: teamName })
  const ana = { sub: `ana-${provider.name}`, email: `ana-${provider.name}@example.com`, name: "Ana do Grupo" }
  const members = () => admin.send<{ results: Member[] }>("GET", `/api/v1/teams/${team.id}/members`).then((r) => r.results)
  const bossPage = await (await browser.newContext({ storageState: await boss.api.http.storageState() })).newPage()

  try {
    await test.step("quem administra liga o grupo ao time", async () => {
      await bossPage.goto("/")
      await openSection(bossPage, "Acesso")
      await bossPage.getByRole("button", { name: `Editar os grupos de ${provider.name}` }).click()
      const form = bossPage.getByRole("form", { name: `Grupos de ${provider.name}` })
      await form.getByLabel("Campo do token com os grupos").fill("groups")
      await form.getByRole("button", { name: "Ligar grupo" }).click()
      await form.getByLabel("Grupo no provedor da ligação 1").fill("/dados/cuidam")
      await form.getByRole("combobox", { name: "Time da ligação 1", exact: true }).click()
      await bossPage.getByRole("option", { name: teamName }).click()
      await form.getByRole("button", { name: "Salvar" }).click()
      await expect(bossPage.getByText(`Grupos de ${provider.name} salvos`)).toBeVisible()
    })

    await test.step("no login, a pessoa entra no time, e a tela não deixa mudá-la à mão", async () => {
      expect(await provider.enter(page, { ...ana, groups: ["/dados/cuidam", "/outro"] })).toContain("groups")
      expect(await members()).toMatchObject([{ email: ana.email, role: "member", fromGroup: true, fixed: true }])
      await openSection(page, "Times")
      await expect(page.getByRole("button", { name: new RegExp(`^${teamName}`) })).toBeVisible()

      await openSection(bossPage, "Times")
      await bossPage.getByRole("button", { name: new RegExp(`^${teamName}`) }).click()
      const row = bossPage.getByRole("list", { name: `Membros de ${teamName}` }).getByRole("listitem")
      await expect(row).toContainText("pelo grupo")
      await expect(row.getByRole("button")).toHaveCount(0)
      const [{ userId }] = await members()
      expect((await admin.fetch("DELETE", `/api/v1/teams/${team.id}/members/${userId}`)).status()).toBe(409)
    })

    await test.step("o campo que falta não tira ninguém, e quem administra vê o problema", async () => {
      await provider.enter(page, ana)
      expect(await members()).toMatchObject([{ email: ana.email, fromGroup: true, fixed: false }])
      await bossPage.reload()
      await openSection(bossPage, "Acesso")
      await expect(bossPage.getByText("Um login veio sem os grupos", { exact: false })).toContainText("Ninguém saiu de time por isso")

      // Mudar o papel à mão não a prende ao time: o próximo login com os grupos volta a mandar.
      const [{ userId }] = await members()
      await admin.send("PUT", `/api/v1/teams/${team.id}/members/${userId}`, { role: "maintainer" })
      expect(await members()).toMatchObject([{ role: "maintainer", fromGroup: true, fixed: false }])
    })

    await test.step("fora do grupo, sai do time; incluída à mão, fica", async () => {
      await provider.enter(page, { ...ana, groups: ["/outro"] })
      expect(await members()).toEqual([])
      await bossPage.reload()
      await openSection(bossPage, "Acesso")
      await expect(bossPage.getByRole("button", { name: `Editar os grupos de ${provider.name}` })).toBeVisible()
      await expect(bossPage.getByText("Um login veio sem os grupos", { exact: false })).toHaveCount(0)
      await admin.send("POST", `/api/v1/teams/${team.id}/members`, { email: ana.email, role: "member" })
      await provider.enter(page, { ...ana, groups: [] })
      expect(await members()).toMatchObject([{ email: ana.email, fromGroup: false, fixed: false }])
    })
  } finally {
    await bossPage.context().close()
    await provider.remove()
    await admin.send("DELETE", `/api/v1/teams/${team.id}`)
  }
})

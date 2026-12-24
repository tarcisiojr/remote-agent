import { Api } from "../../support/api.ts"
import { newLoginProvider } from "../../support/identidade.ts"
import { expect, test } from "../../support/test.ts"
import { openSection } from "../../support/ui.ts"

interface Member {
  userId: string
  email: string
  fromGroup: boolean
  fixed: boolean
  via?: string[]
}

test("o provedor muda o grupo por SCIM, e o time muda na hora, sem outro login", async ({ page, browser, admin, newPerson }) => {
  const boss = await newPerson("Gil", "admin")
  const provider = await newLoginProvider(admin)
  const teamName = `SCIM ${provider.name}`
  const groupName = `Dados ${provider.name}`
  const team = await admin.send<{ id: string }>("POST", "/api/v1/teams", { name: teamName })
  const ana = { sub: `ana-${provider.name}`, email: `ana-${provider.name}@example.com`, name: "Ana do SCIM" }
  const members = () => admin.send<{ results: Member[] }>("GET", `/api/v1/teams/${team.id}/members`).then((r) => r.results)
  const bossPage = await (await browser.newContext({ storageState: await boss.api.http.storageState() })).newPage()
  const outside = await Api.anonymous()
  await admin.send("PUT", `/api/v1/access/scim/${provider.id}`, {
    enabled: true,
    claim: "sub",
    maxBlocksPerHour: 10,
    maxLeavesPerHour: 1,
  })
  const { secret } = await admin.send<{ secret: string }>("POST", `/api/v1/access/scim/${provider.id}/tokens`, {})
  const scim = async (method: string, path: string, data?: object) => {
    const headers = { Authorization: `Bearer ${secret}`, "Content-Type": "application/scim+json" }
    const response = await outside.http.fetch(`/api/scim/v2${path}`, { method, headers, data })
    const text = await response.text()
    return { status: response.status(), body: text ? JSON.parse(text) : undefined }
  }
  const change = (id: string, ...Operations: object[]) =>
    scim("PATCH", `/Groups/${id}`, { schemas: ["urn:ietf:params:scim:api:messages:2.0:PatchOp"], Operations })
  const openAccess = async () => {
    await bossPage.goto("/")
    await openSection(bossPage, "Acesso")
  }
  const teamButton = page.getByRole("button", { name: new RegExp(`^${teamName}`) })
  let person = ""
  let group = ""

  try {
    await test.step("o provedor manda a pessoa e o grupo, e quem administra o liga ao time", async () => {
      await provider.enter(page, ana)
      person = (await scim("POST", "/Users", { userName: ana.email, externalId: ana.sub, displayName: ana.name })).body.id
      const created = await scim("POST", "/Groups", {
        schemas: ["urn:ietf:params:scim:schemas:core:2.0:Group"],
        displayName: groupName,
        members: [{ value: person }, { value: "de-outro-lugar" }],
      })
      expect(created).toMatchObject({ status: 201, body: { displayName: groupName } })
      group = created.body.id
      expect(await members()).toEqual([])

      await openAccess()
      await bossPage.getByRole("button", { name: `Editar os grupos de ${provider.name}` }).click()
      const form = bossPage.getByRole("form", { name: `Grupos de ${provider.name}` })
      await form.getByRole("combobox", { name: "De onde vêm os grupos" }).click()
      await bossPage.getByRole("option", { name: "Do provedor, por SCIM" }).click()
      await form.getByRole("button", { name: "Ligar grupo" }).click()
      await form.getByRole("combobox", { name: "Grupo no provedor da ligação 1" }).click()
      await bossPage.getByRole("option", { name: groupName }).click()
      await form.getByRole("combobox", { name: "Time da ligação 1", exact: true }).click()
      await bossPage.getByRole("option", { name: teamName }).click()
      await form.getByRole("button", { name: "Salvar" }).click()
      await expect(bossPage.getByText(`Grupos de ${provider.name} salvos`)).toBeVisible()
      expect(await members()).toMatchObject([{ email: ana.email, fromGroup: true, fixed: true, via: [groupName] }])
    })

    await test.step("a tela diz de que grupo ela veio e qual membro não foi achado", async () => {
      const received = bossPage.getByRole("listitem").filter({ hasText: `${groupName} · 2 membros · ligado a ${teamName}` }).last()
      await bossPage.getByText("Grupos recebidos").click()
      await expect(received).toContainText("não é uma pessoa que este provedor mandou, e não entra no time (de-outro-lugar)")
      await openSection(bossPage, "Times")
      await bossPage.getByRole("button", { name: new RegExp(`^${teamName}`) }).click()
      const row = bossPage.getByRole("list", { name: `Membros de ${teamName}` }).getByRole("listitem")
      await expect(row).toContainText(`pelo grupo ${groupName}`)
      await page.reload()
      await openSection(page, "Times")
      await expect(teamButton).toBeVisible()
    })

    await test.step("tirada do grupo, perde o time sem sair da plataforma", async () => {
      expect((await change(group, { op: "remove", path: `members[value eq "${person}"]` })).status).toBe(204)
      expect(await members()).toEqual([])
      await page.reload()
      await openSection(page, "Uso")
      const sections = page.getByRole("navigation", { name: "Seções das configurações" })
      await expect(sections.getByRole("button", { name: "Times", exact: true })).toHaveCount(0) // era o único dela
      expect((await change(group, { op: "add", path: "members", value: [{ value: person }] })).status).toBe(204)
      expect(await members()).toHaveLength(1)
    })

    await test.step("esvaziar o grupo por engano para no freio, e quem administra fica sabendo", async () => {
      const bia = await newPerson("Bia")
      const [first] = await members()
      const other = { sub: `eva-${provider.name}`, email: `eva-${provider.name}@example.com`, name: "Eva do SCIM" }
      const evaPage = await (await browser.newContext()).newPage()
      await provider.enter(evaPage, other)
      await evaPage.context().close()
      const eva = (await scim("POST", "/Users", { userName: other.email, externalId: other.sub })).body.id
      await change(group, { op: "add", path: "members", value: [{ value: eva }] })
      await admin.send("POST", `/api/v1/teams/${team.id}/members`, { email: bia.email, role: "member" })
      expect(await members()).toHaveLength(3)

      expect((await scim("PUT", `/Groups/${group}`, { displayName: groupName, members: [] })).status).toBe(429)
      expect(await members()).toHaveLength(3)
      expect((await members()).map((m) => m.userId)).toContain(first.userId)
      await openAccess()
      await expect(bossPage.getByText(/o freio segurou uma mudança no grupo/)).toBeVisible()
    })

    await test.step("renomeado no provedor, a ligação espera alguém conferir", async () => {
      expect((await change(group, { op: "replace", path: "displayName", value: `Todos ${provider.name}` })).status).toBe(204)
      await openAccess()
      await expect(bossPage.getByText("1 ligação espera você conferir", { exact: false })).toBeVisible()
      expect(await members()).toHaveLength(3)
    })
  } finally {
    await outside.close()
    await bossPage.context().close()
    await provider.remove()
    await admin.send("DELETE", `/api/v1/teams/${team.id}`)
  }
})

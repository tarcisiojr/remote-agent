import { Api } from "../../support/api.ts"
import { newLoginProvider } from "../../support/identidade.ts"
import { expect, test } from "../../support/test.ts"
import { createSandbox, openSection, openSession, sandboxHeading } from "../../support/ui.ts"

test("o provedor manda a pessoa por SCIM, e desligá-la derruba na hora o que está aberto", async ({ page, browser, admin, newPerson }) => {
  const boss = await newPerson("Gil", "admin")
  const provider = await newLoginProvider(admin)
  const ana = { sub: `ana-${provider.name}`, email: `ana-${provider.name}@example.com`, name: `Ana ${provider.name}` }
  const title = `Desligada ${provider.name}`
  const bossPage = await (await browser.newContext({ storageState: await boss.api.http.storageState() })).newPage()
  // O provedor, simulado: só tem o endereço e o token que a tela mostrou.
  const outside = await Api.anonymous()
  let token = ""
  const scim = async (method: string, path: string, data?: object) => {
    const headers = { Authorization: `Bearer ${token}`, "Content-Type": "application/scim+json" }
    const response = await outside.http.fetch(`/api/scim/v2${path}`, { method, headers, data })
    const text = await response.text()
    return { status: response.status(), body: text ? JSON.parse(text) : undefined }
  }
  const setActive = (id: string, active: boolean) =>
    scim("PATCH", `/Users/${id}`, {
      schemas: ["urn:ietf:params:scim:api:messages:2.0:PatchOp"],
      Operations: [{ op: "replace", path: "active", value: active }],
    })
  let id = ""

  try {
    await test.step("quem administra liga o SCIM e cria o token", async () => {
      await bossPage.goto("/")
      await openSection(bossPage, "Acesso")
      await bossPage.getByRole("button", { name: `Editar o SCIM de ${provider.name}` }).click()
      const form = bossPage.getByRole("form", { name: `SCIM de ${provider.name}` })
      await form.getByRole("switch", { name: "Receber as contas deste provedor" }).click()
      await form.getByRole("button", { name: "Salvar" }).click()
      const connection = bossPage.getByRole("group", { name: `Conexão de ${provider.name}` })
      await expect(connection.getByText("/api/scim/v2", { exact: false })).toBeVisible()
      expect((await scim("GET", "/Users")).status).toBe(401)
      await connection.getByRole("button", { name: "Criar token" }).click()
      token = await connection.getByRole("alert").getByRole("code").innerText()
      await connection.getByRole("button", { name: "Já copiei" }).click()
      await expect(connection.getByText(token)).toHaveCount(0)
    })

    await test.step("a pessoa chega pelo provedor, e o primeiro login a liga à conta", async () => {
      const created = await scim("POST", "/Users", {
        schemas: ["urn:ietf:params:scim:schemas:core:2.0:User"],
        userName: ana.email,
        externalId: ana.sub,
        displayName: ana.name,
        active: true,
      })
      expect(created).toMatchObject({ status: 201, body: { active: true, externalId: ana.sub } })
      id = created.body.id
      expect((await scim("GET", `/Users?filter=${encodeURIComponent(`userName eq "${ana.email}"`)}`)).body.totalResults).toBe(1)
      await provider.enter(page, ana)
      await createSandbox(page, title)
      await openSession(page, title, "aberta")
    })

    await test.step("desligada no provedor, cai na hora e não volta", async () => {
      expect(await setActive(id, false)).toMatchObject({ status: 200, body: { active: false } })
      await expect(page.getByText("Seu login acabou")).toBeVisible()
      await provider.visit(page, ana)
      await expect(page.getByRole("alert")).toContainText("não tem acesso à plataforma")
      await bossPage.reload()
      await openSection(bossPage, "Acesso")
      const row = bossPage.getByRole("listitem").filter({ hasText: `${ana.email} · ${provider.name}, bloqueada por SCIM` })
      await expect(row).toContainText("Reative no provedor")
      await expect(row.getByRole("button", { name: "Liberar" })).toHaveCount(0)
    })

    await test.step("reativada, volta e encontra a sandbox", async () => {
      expect(await setActive(id, true)).toMatchObject({ status: 200, body: { active: true } })
      await provider.enter(page, ana)
      await expect(sandboxHeading(page, title)).toBeVisible()
    })

    await test.step("com o token revogado, o provedor não manda mais nada", async () => {
      await bossPage.getByRole("button", { name: `Revogar o token do SCIM que termina em ${token.slice(-4)}` }).click()
      await bossPage.getByRole("alertdialog").getByRole("button", { name: "Revogar" }).click()
      await expect(bossPage.getByText("Token revogado")).toBeVisible()
      expect((await setActive(id, false)).status).toBe(401)
      await page.reload()
      await expect(sandboxHeading(page, title)).toBeVisible()
    })
  } finally {
    await outside.close()
    await bossPage.context().close()
    await provider.remove()
  }
})

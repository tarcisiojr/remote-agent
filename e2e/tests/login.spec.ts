import { expect, test } from "../support/test.ts"
import { signIn } from "../support/ui.ts"

test("a entrada mostra a marca, e a aba tem os ícones", async ({ page }) => {
  await page.goto("/")
  await expect(page.getByRole("heading", { name: "Remote Agents" }).locator("svg")).toBeVisible()
  // Um arquivo que falta não dá 404: o servidor devolveria a página no lugar.
  const icons = await page.locator('link[rel="icon"], link[rel="apple-touch-icon"]').all()
  expect(icons).toHaveLength(3)
  for (const link of icons) {
    const icon = await page.request.get((await link.getAttribute("href"))!)
    expect(icon.headers()["content-type"]).toMatch(/^image\//)
    expect(icon.headers()["cache-control"]).toBe("no-cache")
  }
})

test("entra, sai e volta à tela de login", async ({ page, person }) => {
  await signIn(page, person)
  await expect(page.getByText("Nenhuma sandbox ainda", { exact: true })).toBeVisible()
  await expect(page.getByText(person.email)).toBeVisible()

  await page.getByRole("button", { name: "Sair" }).click()
  await expect(page.getByLabel("E-mail")).toBeVisible()
  // A sessão acabou no servidor, não só na tela.
  expect((await page.request.get("/api/v1/me")).status()).toBe(401)
})

test("recusa a senha errada e deixa tentar de novo", async ({ page, person }) => {
  await signIn(page, { email: person.email, password: "senha-errada-1" })
  await expect(page.getByText("E-mail ou senha incorretos")).toBeVisible()
  expect((await page.request.get("/api/v1/me")).status()).toBe(401)

  await page.getByLabel("Senha", { exact: true }).fill(person.password)
  await page.getByRole("button", { name: "Entrar", exact: true }).click()
  await expect(page.getByRole("button", { name: "Nova sandbox" })).toBeVisible()
})

test("o primeiro acesso exige trocar a senha", async ({ page, admin }) => {
  const email = `novo-${Date.now()}@example.com`
  const { password } = await admin.send<{ password: string }>("POST", "/api/v1/access/people", {
    name: "Novo",
    email,
    role: "dev",
  })
  await signIn(page, { email, password })
  await page.getByLabel("Nova senha").fill("uma senha bem comprida")
  await page.getByRole("button", { name: "Salvar e entrar" }).click()
  await expect(page.getByRole("button", { name: "Nova sandbox" })).toBeVisible()
})

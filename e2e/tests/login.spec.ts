import { randomBytes } from "node:crypto"

import { ageLogins } from "../support/logins.ts"
import { expect, test } from "../support/test.ts"
import { expectConnected, openSession, signIn } from "../support/ui.ts"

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

test("o login avisa antes de vencer, e quem entra de novo volta à mesma sessão", async ({ page, person }) => {
  const title = "Login que vence"
  await person.createSandbox({ title })
  await signIn(page, person)
  await expectConnected(page, title)
  const terminal = await openSession(page, title, "trabalho")
  await terminal.type("feito antes")
  await terminal.expectText("eco: feito antes")

  // De fábrica ele vale 12 horas: faltam 3 minutos.
  await ageLogins(person.email, "started", 12 * 60 - 3)
  await page.reload()
  await expect(page.getByText(/^Seu login acaba às \d\d:\d\d$/)).toBeVisible()
  await terminal.expectText("eco: feito antes")

  // Entrar de novo daqui não perde o que se escrevia, nem fecha o terminal.
  await page.getByRole("button", { name: "Nova sandbox" }).click()
  const draft = page.getByLabel("Do que se trata")
  await draft.fill("meia frase")
  await page.getByRole("button", { name: "Entrar de novo" }).click()
  const again = page.getByRole("dialog", { name: "Entre de novo para renovar o login" })
  await again.getByLabel("E-mail").fill(person.email)
  await again.getByLabel("Senha", { exact: true }).fill(person.password)
  await again.getByRole("button", { name: "Entrar", exact: true }).click()
  await expect(again).toHaveCount(0)
  await expect(draft).toHaveValue("meia frase")
  await page.keyboard.press("Escape")
  await terminal.type("feito durante")
  await terminal.expectText("eco: feito durante")

  await ageLogins(person.email, "started", 12 * 60 + 5)
  await expect(page.getByText("Seu login acabou")).toBeVisible()
  await expect(terminal.screen).toHaveCount(0)
  expect((await page.request.get("/api/v1/me")).status()).toBe(401)

  await page.getByLabel("E-mail").fill(person.email)
  await page.getByLabel("Senha", { exact: true }).fill(person.password)
  await page.getByRole("button", { name: "Entrar", exact: true }).click()
  await terminal.expectText("eco: feito antes")
  await terminal.type("feito depois")
  await terminal.expectText("eco: feito depois")
})

test("a pessoa vê onde está conectada e sai dos outros navegadores", async ({ page, browser, person }) => {
  await signIn(page, person)
  const other = await (await browser.newContext({ ignoreHTTPSErrors: true })).newPage()
  await signIn(other, person)
  await expect(other.getByRole("button", { name: "Nova sandbox" })).toBeVisible()

  await page.getByRole("button", { name: "Configurações" }).click()
  await page
    .getByRole("navigation", { name: "Seções das configurações" })
    .getByRole("button", { name: "Logins", exact: true })
    .click()
  await expect(page.getByRole("heading", { name: "Onde você está conectado" })).toBeVisible()
  const places = page.getByRole("listitem").filter({ hasText: "Entrou em" })
  await expect(places.filter({ hasText: "este navegador" })).toHaveCount(1)
  // Os dois navegadores e a API do próprio teste, que também entrou.
  await expect(places).toHaveCount(3)

  await page.getByRole("button", { name: "Sair dos outros" }).click()
  await expect(places).toHaveCount(1)
  await expect(other.getByText("Seu login acabou")).toBeVisible()
  expect((await page.request.get("/api/v1/me")).status()).toBe(200)

  await page.getByRole("button", { name: "Sair de todos os navegadores" }).click()
  await page.getByRole("alertdialog").getByRole("button", { name: "Sair de todos" }).click()
  await expect(page.getByLabel("E-mail")).toBeVisible()
  expect((await page.request.get("/api/v1/me")).status()).toBe(401)
})

test("quem administra encerra os logins de alguém, e a pessoa pode voltar", async ({ page, browser, newPerson }) => {
  const [boss, eva] = [await newPerson("Gil", "admin"), await newPerson(`Eva${randomBytes(3).toString("hex")}`)]
  await signIn(page, eva)
  await expect(page.getByRole("button", { name: "Nova sandbox" })).toBeVisible()
  expect((await eva.api.fetch("DELETE", "/api/v1/access/people/qualquer/logins")).status()).toBe(403)

  const bosses = await (await browser.newContext({ ignoreHTTPSErrors: true })).newPage()
  await signIn(bosses, boss)
  await bosses.getByRole("button", { name: "Configurações" }).click()
  await bosses
    .getByRole("navigation", { name: "Seções das configurações" })
    .getByRole("button", { name: "Acesso", exact: true })
    .click()
  await bosses.getByRole("button", { name: `Encerrar os logins de ${eva.name}` }).click()
  await bosses.getByRole("alertdialog").getByRole("button", { name: "Encerrar logins" }).click()

  await expect(page.getByText("Seu login acabou")).toBeVisible()
  await page.getByLabel("E-mail").fill(eva.email)
  await page.getByLabel("Senha", { exact: true }).fill(eva.password)
  await page.getByRole("button", { name: "Entrar", exact: true }).click()
  await expect(page.getByRole("button", { name: "Nova sandbox" })).toBeVisible()
})

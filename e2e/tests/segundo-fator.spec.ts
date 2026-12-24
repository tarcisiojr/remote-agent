import { randomBytes } from "node:crypto"

import { Api } from "../support/api.ts"
import { codeOf } from "../support/segundo-fator.ts"
import { expect, test } from "../support/test.ts"
import { openSection, signIn } from "../support/ui.ts"

test("a pessoa liga o segundo fator, entra com o código e, sem o celular, com um de recuperação", async ({
  page,
  browser,
  newPerson,
}) => {
  const [boss, ana] = [await newPerson("Gil", "admin"), await newPerson(`Ana${randomBytes(3).toString("hex")}`)]
  let secret = ""
  let recovery: string[] = []

  await test.step("liga lendo a chave, e os códigos de recuperação aparecem uma vez", async () => {
    await signIn(page, ana)
    await openSection(page, "Senha e segundo fator")
    await page.getByRole("button", { name: "Ligar segundo fator" }).click()
    await page.getByLabel("Sua senha").fill(ana.password)
    await page.getByRole("button", { name: "Continuar" }).click()
    await expect(page.getByRole("img", { name: "QR code com a chave do segundo fator" })).toBeVisible()
    secret = (await page.getByText(/^([A-Z2-7]{4} ?){8}$/).innerText()).replaceAll(" ", "")
    await page.getByLabel("Código do aplicativo").fill(codeOf(secret))
    await page.getByRole("button", { name: "Ligar", exact: true }).click()
    const codes = page.getByRole("group", { name: "Guarde os códigos de recuperação" })
    await expect(codes.getByRole("listitem")).toHaveCount(10)
    recovery = await codes.getByRole("listitem").allInnerTexts()
    await codes.getByRole("button", { name: "Já guardei" }).click()
    await expect(page.getByText("Restam 10 códigos de recuperação.")).toBeVisible()
    // O outro login dela, sem o código, caiu.
    expect((await ana.api.fetch("GET", "/api/v1/me")).status()).toBe(401)
  })

  await test.step("a senha certa não basta: sem o código, nada abre", async () => {
    await page.getByRole("button", { name: "Sair" }).click()
    await expect(page.getByLabel("E-mail")).toBeVisible() // recarregar antes cancelaria a saída
    await signIn(page, ana)
    await expect(page.getByLabel("Código do aplicativo")).toBeFocused()
    expect((await page.request.get("/api/v1/me")).status()).toBe(401)
    expect((await page.request.get("/api/v1/sandboxes")).status()).toBe(401)
    await page.getByLabel("Código do aplicativo").fill("000000")
    await page.getByRole("button", { name: "Entrar", exact: true }).click()
    await expect(page.getByText(/^Código incorreto ou já usado/i)).toBeVisible()
  })

  await test.step("entra com o código, que não serve de novo", async () => {
    const code = codeOf(secret, "next")
    await page.getByLabel("Código do aplicativo").fill(`${code.slice(0, 3)} ${code.slice(3)}`)
    await page.getByRole("button", { name: "Entrar", exact: true }).click()
    await expect(page.getByRole("button", { name: "Nova sandbox" })).toBeVisible()

    const other = await Api.anonymous()
    expect((await other.fetch("POST", "/api/auth/password", { email: ana.email, password: ana.password })).status()).toBe(403)
    const again = await other.fetch("POST", "/api/auth/second-factor", { code })
    expect(again.status()).toBe(401)
    expect(await again.text()).toContain("wrong_code")
    await other.close()
  })

  await test.step("sem o celular, um código de recuperação entra uma vez", async () => {
    await page.getByRole("button", { name: "Sair" }).click()
    await expect(page.getByLabel("E-mail")).toBeVisible() // recarregar antes cancelaria a saída
    await signIn(page, ana)
    await page.getByRole("button", { name: /usar um código de recuperação/ }).click()
    await page.getByLabel("Código de recuperação").fill(recovery[0])
    await page.getByRole("button", { name: "Entrar", exact: true }).click()
    await openSection(page, "Senha e segundo fator")
    await expect(page.getByText("Restam 9 códigos de recuperação. Não guardou? Gere outros.")).toBeVisible()

    await page.getByRole("button", { name: "Desligar" }).click()
    await page.getByLabel("Sua senha").fill(ana.password)
    await page.getByRole("button", { name: /usar um código de recuperação/ }).click()
    await page.getByLabel("Código de recuperação").fill(recovery[0])
    await page.getByRole("button", { name: "Desligar", exact: true }).click()
    await expect(page.getByText(/^Código de recuperação incorreto ou já usado/)).toBeVisible()
  })

  await test.step("quem administra o zera, e a pessoa volta a entrar só com a senha", async () => {
    const bosses = await (await browser.newContext({ ignoreHTTPSErrors: true })).newPage()
    await signIn(bosses, boss)
    await openSection(bosses, "Acesso")
    await expect(bosses.getByText(`${ana.email} · senha e segundo fator`)).toBeVisible()
    await bosses.getByRole("button", { name: `Zerar o segundo fator de ${ana.name}` }).click()
    await bosses.getByRole("alertdialog").getByRole("button", { name: "Zerar segundo fator" }).click()
    await expect(page.getByText("Seu login acabou")).toBeVisible()
    await signIn(page, ana)
    await expect(page.getByRole("button", { name: "Nova sandbox" })).toBeVisible()

    const audit = await boss.api.fetch("GET", "/api/v1/audit?_limit=200").then((r) => r.text())
    for (const action of ["login.second_factor_on", "login.recovery_code", "person.second_factor_reset"]) {
      expect(audit).toContain(action)
    }
    for (const kept of [secret, ...recovery]) expect(audit).not.toContain(kept)
    await bosses.context().close()
  })
})

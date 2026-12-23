import { randomBytes } from "node:crypto"

import { Api } from "../../support/api.ts"
import { newLoginProvider } from "../../support/identidade.ts"
import { adminPassword } from "../../support/platform.ts"
import { codeOf, turnOnFactor } from "../../support/segundo-fator.ts"
import { expect, test } from "../../support/test.ts"
import { openSection, signIn } from "../../support/ui.ts"

async function setRule(api: Api, secondFactor: string) {
  const { name, policy } = await api.send<{ name: string; policy: { login?: object } }>("GET", "/api/v1/organization")
  const login = { ...policy.login, secondFactor }
  return api.fetch("PUT", "/api/v1/organization", { name, policy: { ...policy, login } })
}

test("a organização exige o segundo fator, e quem não tem o liga ao entrar", async ({ page, admin, newPerson }) => {
  const [boss, ana] = [await newPerson("Gil", "admin"), await newPerson("Ana")]
  await admin.send("PUT", "/api/v1/token-policy", { enabled: true, maxDays: 30, loginDays: 30 })
  const { secret: token } = await ana.api.send<{ secret: string }>("POST", "/api/v1/tokens", {
    name: `ci-${randomBytes(4).toString("hex")}`,
    scopes: ["sandboxes:read"],
    expiresInDays: 1,
  })
  const script = await Api.anonymous()
  const withToken = () =>
    script.http.fetch("/api/v1/sandboxes", { headers: { Authorization: `Bearer ${token}` } }).then((r) => r.status())
  expect(await withToken()).toBe(200)
  await signIn(page, ana)
  await expect(page.getByRole("button", { name: "Nova sandbox" })).toBeVisible()

  // Quem ainda não tem não pode exigir: ficaria de fora da própria regra.
  const refused = await setRule(boss.api, "everyone")
  expect(refused.status()).toBe(409)
  expect(await refused.text()).toContain("Senha e segundo fator")

  await turnOnFactor(boss.api, boss.password)
  // Os outros cenários usam este login: ele precisa atravessar a regra.
  const shared = await turnOnFactor(admin, adminPassword)
  try {
    expect((await setRule(boss.api, "everyone")).ok()).toBe(true)

    await test.step("o login dela cai, e o token para", async () => {
      await expect(page.getByText("Seu login acabou")).toBeVisible()
      expect(await withToken()).toBe(401)
    })

    await test.step("a senha leva só a ligar o fator, e nada mais abre antes", async () => {
      await signIn(page, ana)
      await expect(page.getByRole("heading", { name: "Ligue o segundo fator para entrar" })).toBeVisible()
      expect((await page.request.get("/api/v1/me")).status()).toBe(401)
      const secret = (await page.getByText(/^([A-Z2-7]{4} ?){8}$/).innerText()).replaceAll(" ", "")
      await page.getByLabel("Código do aplicativo").fill(codeOf(secret))
      await page.getByRole("button", { name: "Ligar e entrar" }).click()
      await expect(page.getByText("Guarde os códigos de recuperação")).toBeVisible()
      await page.getByRole("button", { name: "Já guardei, entrar" }).click()
      await expect(page.getByRole("button", { name: "Nova sandbox" })).toBeVisible()
      expect(await withToken()).toBe(200)
    })

    await test.step("enquanto a regra vale, não dá para desligar", async () => {
      await openSection(page, "Senha e segundo fator")
      await expect(page.getByText(/A organização o exige/)).toBeVisible()
      await expect(page.getByRole("button", { name: "Desligar" })).toHaveCount(0)
      const off = await admin.fetch("POST", "/api/v1/me/second-factor/disable", {
        password: adminPassword,
        code: shared.recoveryCodes[1],
      })
      expect(off.status()).toBe(409)
    })
  } finally {
    await setRule(boss.api, "optional")
    await shared.turnOff()
    await script.close()
  }
})

test("o SSO recusa quem o provedor não confirmou com segundo fator, e diz o que fazer", async ({ page, admin }) => {
  const provider = await newLoginProvider(admin, { requireAmr: ["mfa"] })
  const ana = { sub: `ana-${provider.name}`, email: `ana-${provider.name}@example.com`, name: "Ana do SSO" }
  try {
    await provider.visit(page, { ...ana, amr: ["pwd"] })
    await expect(page.getByRole("alert")).toContainText("Ligue a verificação em duas etapas na sua conta do provedor")
    expect((await page.request.get("/api/v1/me")).status()).toBe(401)

    await provider.enter(page, { ...ana, amr: ["pwd", "mfa"] })
    expect((await page.request.get("/api/v1/me")).status()).toBe(200)
  } finally {
    await provider.remove()
  }
})

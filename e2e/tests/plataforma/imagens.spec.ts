import type { Page } from "@playwright/test"

import type { Api } from "../../support/api.ts"
import { expect, test } from "../../support/test.ts"
import { expectConnected, signIn } from "../../support/ui.ts"

const FLAW = "CVE-2099-0002"

/** Uma imagem com a versão pedida do lodash; a base de falhas dos testes só conhece a antiga. */
const dockerfile = (base: string, lodash: string) => `FROM ${base}
RUN mkdir -p ~/app/node_modules/lodash && echo '{"name":"lodash","version":"${lodash}"}' > ~/app/node_modules/lodash/package.json
USER dev
`

async function revokeAll(admin: Api) {
  const { results } = await admin.send<{ results: { id: string; revokedAt?: string }[] }>("GET", "/api/v1/image-exceptions?_limit=200")
  for (const { id, revokedAt } of results) {
    if (!revokedAt) await admin.send("DELETE", `/api/v1/image-exceptions/${id}`)
  }
}

async function openSection(page: Page, name: string) {
  await page
    .getByRole("navigation", { name: "Seções das configurações" })
    .getByRole("button", { name, exact: true })
    .click()
}

async function build(page: Page, content: string) {
  await page.getByLabel("Dockerfile", { exact: true }).fill(content)
  await page.getByRole("button", { name: "Salvar versão" }).click()
}

test.afterEach(({ admin }) => revokeAll(admin))

test("a versão com falha crítica é impedida, e só vale com uma exceção", async ({ page, admin, newPerson }) => {
  test.setTimeout(420_000)
  const boss = await newPerson("Rui", "admin")
  const { results } = await admin.send<{ results: { id: string; source: string }[] }>("GET", "/api/v1/blueprints?_limit=200")
  const original = results.find((b) => b.source === "builtin")!
  const blueprint = await boss.api.send<{ id: string; name: string }>("POST", `/api/v1/blueprints/${original.id}/duplicate`)
  const { baseImage } = await boss.api.send<{ baseImage: string }>("GET", `/api/v1/blueprints/${blueprint.id}`)
  const create = () => boss.api.fetch("POST", "/api/v1/sandboxes", { title: "Com a exceção", blueprint: blueprint.id })

  await signIn(page, boss)
  await page.getByRole("button", { name: "Configurações" }).click()
  await openSection(page, "Blueprints")
  await page.getByRole("button", { name: `Abrir blueprint ${blueprint.name}`, exact: true }).click()
  const alert = page.getByRole("alert")

  await test.step("a versão com o pacote corrigido vale, depois de verificada", async () => {
    await page.getByRole("button", { name: "Adicionar Dockerfile" }).click()
    await build(page, dockerfile(baseImage, "4.17.21"))
    await expect(page.getByText(/^Versão \d+ em vigor\./)).toBeVisible({ timeout: 180_000 })
    await expect(page.getByText("Nenhuma falha a impedir.").first()).toBeVisible()
  })
  const current = (await page.getByText(/^Versão \d+ em vigor\./).textContent())!.match(/\d+/)![0]

  await test.step("a versão com o pacote antigo é impedida, e a anterior continua", async () => {
    await build(page, dockerfile(baseImage, "4.17.4"))
    await expect(alert).toContainText("foi impedida", { timeout: 180_000 })
    await expect(alert).toContainText(`A versão ${current} continua valendo.`)
    await expect(page.getByText(`Versão ${current} em vigor.`)).toBeVisible()
  })

  await test.step("no celular e só com o teclado, dá para ler a falha e aceitá-la", async () => {
    await page.setViewportSize({ width: 390, height: 844 })
    await alert.getByRole("button", { name: "Ver falhas" }).focus()
    await page.keyboard.press("Enter")
    await expect(page.getByRole("heading", { name: /^Verificação da versão/ })).toBeFocused()
    const flaw = page.getByRole("listitem").filter({ hasText: FLAW }).last()
    await expect(flaw).toContainText("lodash 4.17.4")
    await expect(flaw).toContainText("Impede")
    // A falha da imagem da plataforma aparece à parte, e não impede.
    await expect(page.getByRole("heading", { name: /^Da imagem base/ })).toBeVisible()
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true)

    await page.getByRole("button", { name: `Aceitar ${FLAW} em lodash` }).focus()
    await page.keyboard.press("Enter")
    await expect(page.getByLabel("Por que aceitar")).toBeFocused()
    await page.keyboard.type("O lodash só roda no build deste projeto.")
    await page.getByRole("button", { name: "Registrar exceção" }).focus()
    await page.keyboard.press("Enter")
    await expect(page.getByText(/^Exceção registrada até/)).toBeVisible()
    await page.setViewportSize({ width: 1280, height: 720 })
  })

  await test.step("com a exceção, a versão nova passa a valer e abre uma sandbox", async () => {
    await expect(alert).toHaveCount(0)
    await expect(page.getByText(`Versão ${Number(current) + 1} em vigor.`)).toBeVisible()
    const created = await create()
    expect(created.ok(), await created.text()).toBe(true)
    await expectConnected(page, "Com a exceção")
  })

  await test.step("encerrada a exceção, volta a valer a regra, e a auditoria guarda", async () => {
    await openSection(page, "Segurança")
    await page.getByRole("button", { name: `Encerrar a exceção: ${FLAW} em lodash` }).click()
    await page.getByRole("alertdialog").getByRole("button", { name: "Encerrar" }).click()
    await expect(page.getByRole("button", { name: `Encerrar a exceção: ${FLAW} em lodash` })).toHaveCount(0)
    const refused = await create()
    expect(refused.ok()).toBe(false)
    expect(await refused.text()).toContain("impedida")
    const audit = await admin.fetch("GET", "/api/v1/audit?_limit=200").then((r) => r.text())
    expect(audit).toContain("image_exception.create")
    expect(audit).toContain("image_exception.revoke")
  })
})

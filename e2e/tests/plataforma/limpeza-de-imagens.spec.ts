import type { Api } from "../../support/api.ts"
import { expect, test } from "../../support/test.ts"
import { expectConnected, sandboxAction, signIn } from "../../support/ui.ts"

interface Version {
  version: number
  status: string
}

/** Salva uma versão que só muda um arquivo e espera ela valer. */
async function build(api: Api, id: string, base: string, mark: string): Promise<number> {
  const { versions: before } = await api.send<{ versions?: Version[] }>("GET", `/api/v1/blueprints/${id}`)
  const { version } = await api.send<{ version: Version }>("PUT", `/api/v1/blueprints/${id}`, {
    baseVersion: Math.max(0, ...(before ?? []).map((v) => v.version)),
    devcontainer: JSON.stringify({ name: "Limpeza", build: { dockerfile: "Dockerfile" } }),
    dockerfile: `FROM ${base}\nRUN echo ${mark} > ~/versao\n`,
  })
  await expect
    .poll(
      async () => {
        const { versions } = await api.send<{ versions: Version[] }>("GET", `/api/v1/blueprints/${id}`)
        return versions.find((v) => v.version === version.version)?.status
      },
      { message: `versão ${version.version} pronta`, timeout: 180_000 }
    )
    .toBe("ready")
  return version.version
}

test.afterEach(({ admin }) => admin.send("PUT", "/api/v1/image-cleanup", { mode: "off" }))

test("a imagem que ninguém usa aparece no relatório e é apagada; a da suspensa fica", async ({ page, admin, newPerson }) => {
  test.setTimeout(600_000)
  const boss = await newPerson("Lia", "admin")
  const { results } = await admin.send<{ results: { id: string; source: string }[] }>("GET", "/api/v1/blueprints?_limit=200")
  const original = results.find((b) => b.source === "builtin")!
  const { id } = await boss.api.send<{ id: string }>("POST", `/api/v1/blueprints/${original.id}/duplicate`)
  const { baseImage } = await boss.api.send<{ baseImage: string }>("GET", `/api/v1/blueprints/${id}`)

  // Cada sandbox segura a imagem da versão em que nasceu, mesmo suspensa.
  const first = await build(boss.api, id, baseImage, "primeira")
  const gone = await boss.createSandbox({ title: "Vai embora", blueprint: id })
  const second = await build(boss.api, id, baseImage, "segunda")
  const kept = await boss.createSandbox({ title: "Fica suspensa", blueprint: id })
  await boss.api.send("POST", `/api/v1/sandboxes/${kept.id}/suspend`)
  await expect.poll(async () => (await boss.api.sandbox(kept.id)).state, { timeout: 60_000 }).toBe("suspended")
  const third = await build(boss.api, id, baseImage, "terceira")
  await boss.api.send("DELETE", `/api/v1/sandboxes/${gone.id}`)
  await expect.poll(async () => (await boss.api.fetch("GET", `/api/v1/sandboxes/${gone.id}`)).status(), { timeout: 60_000 }).toBe(404)

  await signIn(page, boss)
  await page.getByRole("button", { name: "Configurações" }).click()
  await page
    .getByRole("navigation", { name: "Seções das configurações" })
    .getByRole("button", { name: "Segurança", exact: true })
    .click()
  const mode = page.getByRole("combobox", { name: "O que fazer com elas" })
  const list = page.getByRole("list", { name: "Imagens sem uso" })
  const image = (version: number) => list.getByRole("listitem").filter({ hasText: `blueprint-${id}:${version}-` })

  await test.step("desligada, só dá para ligar o relatório", async () => {
    await expect(mode).toHaveText(/Desligado/)
    await mode.click()
    await expect(page.getByRole("option", { name: /^Apagar depois de 7 dias/ })).toBeDisabled()
    await page.getByRole("option", { name: "Só relatar" }).click()
  })

  await test.step("a lista tem a que sobrou, e não a da suspensa nem a em vigor", async () => {
    await expect(page.getByText(/imagem sem uso|imagens sem uso, cerca de/)).toBeVisible({ timeout: 90_000 })
    const more = page.getByRole("button", { name: /^Mostrar todas/ })
    if (await more.isVisible()) await more.click()
    await expect(image(first)).toBeVisible()
    await expect(image(second)).toHaveCount(0)
    await expect(image(third)).toHaveCount(0)
  })

  await test.step("apagar exige confirmar, e a lista passa a dizer quando", async () => {
    await mode.click()
    await page.getByRole("option", { name: /^Apagar depois de 7 dias/ }).click()
    await page.getByRole("alertdialog", { name: "Apagar imagens sem uso?" }).getByRole("button", { name: "Ligar a limpeza" }).click()
    await expect(image(first)).toContainText("Sai em")
  })

  await test.step("quem administra apaga uma antes da hora", async () => {
    await image(first).getByRole("button", { name: /^Apagar agora/ }).click()
    await page.getByRole("alertdialog").getByRole("button", { name: "Apagar", exact: true }).click()
    await expect(image(first)).toHaveCount(0)
    const audit = await admin.fetch("GET", "/api/v1/audit?_limit=200").then((r) => r.text())
    expect(audit).toContain(`blueprint-${id}:${first}-`)
  })

  await test.step("a suspensa retoma com a imagem dela", async () => {
    await sandboxAction(page, "Fica suspensa", "Retomar")
    await expectConnected(page, "Fica suspensa")
  })
})

import { devices } from "@playwright/test"

import { expect, test } from "../support/test.ts"
import { TerminalPage } from "../support/ui.ts"

const { defaultBrowserType: _, ...phone } = devices["Pixel 7"]
test.use(phone)

test("no celular dá para achar a sessão e falar com o agente", async ({ page, person }) => {
  const { id } = await person.createSandbox({ title: "Pelo celular" })
  await person.api.send("POST", `/api/v1/sandboxes/${id}/sessions`, { name: "conversa" })
  await page.context().addCookies((await person.api.http.storageState()).cookies)
  await page.goto("/")

  // A visão geral cabe na largura da tela e leva à sessão.
  const row = page.getByRole("listitem").getByRole("button", { name: /conversa/ })
  await expect(row).toBeVisible()
  const overflow = () => page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth)
  expect(await overflow()).toBeLessThanOrEqual(0)
  await row.tap()

  const terminal = new TerminalPage(page)
  await terminal.expectText("eco>")
  await page.getByRole("textbox", { name: "Mensagem para o agente" }).fill("oi do celular")
  await page.getByRole("button", { name: "Enviar", exact: true }).tap()
  await terminal.expectText("eco: oi do celular")
  expect(await overflow()).toBeLessThanOrEqual(0)

  await page.getByRole("button", { name: "Voltar à visão geral" }).tap()
  await expect(row).toBeVisible()
  await page.locator('[data-slot="sidebar-trigger"]').tap()
  await expect(page.getByRole("button", { name: "Nova sandbox" })).toBeInViewport()
})

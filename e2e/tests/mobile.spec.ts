import { devices, type Locator } from "@playwright/test"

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

  await page.getByRole("button", { name: /^Mais ações/ }).tap()
  await page.getByRole("menuitem", { name: "Voltar à visão geral" }).tap()
  await expect(row).toBeVisible()
  await page.locator('[data-slot="sidebar-trigger"]').tap()
  await expect(page.getByRole("button", { name: "Nova sandbox" })).toBeInViewport()
})

/** Letras inteiras à vista no título do cabeçalho, sem contar as reticências. */
const visibleTitle = (title: Locator) =>
  title.locator("span > span").evaluateAll((parts) =>
    parts
      .map((part) => {
        const text = part.firstChild!
        const range = document.createRange()
        const right = (i: number) => {
          range.setStart(text, i)
          range.setEnd(text, i + 1)
          return range.getBoundingClientRect().right
        }
        const letters = [...text.textContent!]
        const end = part.getBoundingClientRect().right
        if (right(letters.length - 1) <= end + 1) {
          return text.textContent
        }
        const ellipsis = right(1) - right(0)
        return `${letters.filter((_, i) => right(i) <= end - ellipsis + 1).join("")}…`
      })
      .join("")
  )

test("na tela mais estreita dá para saber em qual sessão se está", async ({ page, person }) => {
  await page.setViewportSize({ width: 320, height: 640 })
  const { id } = await person.createSandbox({ title: "Tela estreita" })
  const names = ["issue-12-corrigir-o-login", "issue-12-corrigir-a-senha"]
  for (const name of names) {
    await person.api.send("POST", `/api/v1/sandboxes/${id}/sessions`, { name })
  }
  await page.context().addCookies((await person.api.http.storageState()).cookies)
  await page.goto("/")

  const more = page.getByRole("button", { name: /^Mais ações/ })
  const seen: string[] = []
  for (const name of names) {
    await page.getByRole("listitem").getByRole("button", { name: new RegExp(name) }).tap()
    const title = page.getByRole("button", { name: `${name}: vínculos e atividade` })
    await expect(title).toBeVisible()
    await expect(page.getByRole("button", { name: "Encerrar sessão" })).toBeInViewport({ ratio: 1 })
    seen.push(await visibleTitle(title))
    expect(seen.at(-1)!.replaceAll("…", "").length).toBeGreaterThanOrEqual(12)
    expect(await page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth)).toBeLessThanOrEqual(0)

    // O nome inteiro está a um toque.
    await title.tap()
    await expect(page.getByRole("dialog").getByText(name, { exact: true }).first()).toBeVisible()
    await page.keyboard.press("Escape")

    // O que não coube no cabeçalho abre pelo menu, que recebe o foco de volta.
    await more.tap()
    await page.getByRole("menuitem", { name: "Mudanças" }).tap()
    await expect(page.getByRole("dialog", { name: "Mudanças" })).toBeVisible()
    await page.keyboard.press("Escape")
    await expect(more).toBeFocused()

    await more.tap()
    await page.getByRole("menuitem", { name: "Voltar à visão geral" }).tap()
  }
  expect(seen[0]).not.toBe(seen[1])
})

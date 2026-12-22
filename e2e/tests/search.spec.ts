import type { Page } from "@playwright/test"

import { REPO_URL } from "../support/platform.ts"
import { expect, test } from "../support/test.ts"
import { expectConnected, openSession, sandboxHeading, TerminalPage } from "../support/ui.ts"

const palette = (page: Page) => page.getByRole("dialog", { name: "Ir para" })

/** Abre a paleta pelo atalho, de onde o foco estiver, e digita nela. */
async function goTo(page: Page, text: string) {
  await page.keyboard.press("Control+Shift+K")
  await expect(palette(page).getByRole("combobox")).toBeFocused()
  await page.keyboard.type(text)
}

/** Digita sem clicar no terminal: só chega ao agente se o foco já estiver nele. */
async function typeWhereFocusIs(page: Page, line: string) {
  await expect(palette(page)).toHaveCount(0)
  await expect(page.getByRole("textbox", { name: "Terminal input" })).toBeFocused()
  await page.keyboard.type(line)
  await page.keyboard.press("Enter")
  // A linha inteira: o que vazasse da paleta para o terminal viria antes dela.
  await new TerminalPage(page).expectText(`eco: ${line}`)
}

test("acha a sandbox por título e por repositório, e a suspensa continua suspensa", async ({ app, person }) => {
  await person.api.send("POST", "/api/v1/connections", {
    provider: "gitlab",
    token: "token-ana",
    repositories: { all: true, only: [] },
  })
  const [login] = await Promise.all([
    person.createSandbox({ title: "Corrigir o login" }),
    person.createSandbox({ title: "Cobrança mensal", repoUrl: REPO_URL }),
  ])
  await expectConnected(app, "Corrigir o login")
  await expectConnected(app, "Cobrança mensal")
  const search = app.getByRole("searchbox", { name: "Procurar sessões e sandboxes" })
  const results = app.getByRole("status").filter({ hasText: /^1 sandbox$/ })

  await search.fill("COBRANCA")
  await expect(results).toBeVisible()
  await expect(sandboxHeading(app, "Cobrança mensal")).toBeVisible()
  await expect(sandboxHeading(app, "Corrigir o login")).toHaveCount(0)
  await app.getByRole("button", { name: "Limpar" }).click()
  await expect(sandboxHeading(app, "Corrigir o login")).toBeVisible()

  await search.fill("acme/api")
  await expect(app.getByTitle("repositório: git.example.com/acme/api").locator("mark")).toHaveText("acme/api")
  await expect(sandboxHeading(app, "Corrigir o login")).toHaveCount(0)

  await person.api.send("POST", `/api/v1/sandboxes/${login.id}/suspend`)
  await expect.poll(async () => (await person.api.sandbox(login.id)).state, { timeout: 60_000 }).toBe("suspended")
  await goTo(app, "login")
  await expect(palette(app).getByRole("option", { selected: true })).toHaveText(/Corrigir o login\s*suspensa/)
  await app.keyboard.press("Enter")
  // A busca da barra a escondia: ela aparece, com o foco, e nada a retoma.
  await expect(sandboxHeading(app, "Corrigir o login")).toBeFocused()
  await expect(sandboxHeading(app, "Corrigir o login")).toHaveText(/suspensa$/)
  expect((await person.api.sandbox(login.id)).state).toBe("suspended")
})

test("vai a outra sessão sem tirar as mãos do terminal", async ({ app, person }) => {
  const { id } = await person.createSandbox({ title: "Duas conversas" })
  await expectConnected(app, "Duas conversas")
  await openSession(app, "Duas conversas", "primeira")
  await openSession(app, "Duas conversas", "segunda")
  await expect(app).toHaveURL(new RegExp(`#/sandbox/${id}/segunda$`))
  await typeWhereFocusIs(app, "na segunda")

  await goTo(app, "primeira")
  await expect(palette(app).getByRole("option", { selected: true })).toContainText("primeira")
  await app.keyboard.press("Enter")
  await expect(app).toHaveURL(new RegExp(`#/sandbox/${id}/primeira$`))
  await typeWhereFocusIs(app, "cheguei")

  await goTo(app, "desisti")
  await app.keyboard.press("Escape")
  await typeWhereFocusIs(app, "depois do Esc")

  // Fechar pelo atalho também devolve o foco, mesmo depois de já ter escolhido um destino.
  await goTo(app, "")
  await app.keyboard.press("Control+Shift+K")
  await typeWhereFocusIs(app, "depois do atalho")
})

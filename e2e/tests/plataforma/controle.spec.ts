import type { Page } from "@playwright/test"

import { ageOwner } from "../../support/logins.ts"
import { REPO_URL } from "../../support/platform.ts"
import { commitMessage, mergeRequestText } from "../../support/scm.ts"
import { makeTeam, setSharing, shareWith } from "../../support/sharing.ts"
import { expect, test } from "../../support/test.ts"
import { expectConnected, openSession, signIn, TerminalPage } from "../../support/ui.ts"

// Um de cada vez: mudam as regras da organização, e o fim as devolve ao padrão.
test.describe.configure({ mode: "default" })
test.afterEach(({ admin }) => setSharing(admin, {}))

/** A dona dá o controle a quem está vendo, pela tela dela. */
async function giveControl(page: Page, name: string) {
  await page.getByRole("button", { name: /^Compartilhar/ }).click()
  await page.getByRole("button", { name: `Dar o controle a ${name}` }).click()
  const dialog = page.getByRole("alertdialog", { name: `Dar o controle a ${name}?` })
  await expect(dialog).toContainText("publicar com as suas contas")
  await expect(dialog).toContainText("não se desfaz")
  await dialog.getByRole("button", { name: "Dar o controle" }).click()
  await expect(page.getByText(`${name} pode assumir o controle`)).toBeVisible()
}

async function takeOver(guest: Page) {
  await guest.getByRole("button", { name: "Assumir o controle" }).click()
  await expect(guest.getByText(/Você está digitando na sessão de/)).toBeVisible()
}

const watchingAgain = (guest: Page) => expect(guest.getByText(/Você está acompanhando a sessão de/)).toBeVisible({ timeout: 10_000 })

test("a dona dá o controle por pouco tempo, retoma ao digitar, e o commit diz quem conduziu", async ({
  admin,
  page,
  browser,
  newPerson,
}) => {
  const [ana, duda] = [await newPerson("Ana"), await newPerson("Duda")]
  await makeTeam(admin, [ana, duda])
  await ana.api.send("POST", "/api/v1/connections", {
    provider: "gitlab",
    token: "token-ana",
    repositories: { all: true, only: [] },
  })
  const { id } = await ana.createSandbox({ title: "Em dupla", repoUrl: REPO_URL })
  await signIn(page, ana)
  await expectConnected(page, "Em dupla")
  const terminal = await openSession(page, "Em dupla", "dupla")
  const { guest, shareId } = await shareWith(browser, ana, duda, id, "dupla", "watch")
  const screen = new TerminalPage(guest)
  await screen.expectText("eco>")
  const control = `/api/v1/sandboxes/${id}/shares/${shareId}/control`
  const give = () => ana.api.fetch("POST", control, { seconds: 300 })

  await test.step("de fábrica, ninguém dá o controle", async () => {
    await page.reload() // o convite foi feito por fora desta tela
    await terminal.expectText("eco>")
    await page.getByRole("button", { name: /^Compartilhar/ }).click()
    await expect(page.getByRole("button", { name: "Parar de compartilhar com Duda" })).toBeVisible()
    await expect(page.getByRole("button", { name: /Dar o controle/ })).toHaveCount(0)
    await page.keyboard.press("Escape")
    expect((await give()).status()).toBe(403)
    expect((await duda.api.fetch("GET", `/api/v1/shared-sessions/${shareId}/control`)).status()).not.toBe(101)
  })

  await setSharing(admin, { drive: true })
  await page.reload() // a regra mudou agora
  await terminal.expectText("eco>")

  await test.step("com a regra, a colega digita, e a dona vê quem é", async () => {
    await giveControl(page, "Duda")
    await takeOver(guest)
    await expect(page.getByText("Duda está no controle")).toBeVisible()
    await screen.type("da colega")
    await terminal.expectText("eco: da colega")
    // O controle não abre mais nada da sandbox.
    for (const path of ["changes", "sessions/dupla/terminal"]) {
      expect((await duda.api.fetch("GET", `/api/v1/sandboxes/${id}/${path}`)).status(), path).toBe(404)
    }
    expect((await duda.api.fetch("POST", control, { seconds: 300 })).status()).toBe(404)
  })

  await test.step("o commit e o MR dizem que ela conduziu", async () => {
    await screen.type("publicar agent/em-dupla")
    await terminal.expectText("publicado")
    expect(await commitMessage("acme/api", "agent/em-dupla")).toContain("Agent-Mode: assisted\nDriven-By: Duda")
    expect(await mergeRequestText("agent/em-dupla")).toContain("conduzida também por Duda.")
  })

  await test.step("a dona digita, e a colega volta a só ver", async () => {
    await terminal.type("da dona")
    await watchingAgain(guest)
    await screen.expectText("eco: da dona")
    await expect(page.getByText("O controle da sessão voltou para você")).toBeVisible()
    await guest.getByRole("region", { name: "Tela da sessão, só para ver" }).click()
    await guest.keyboard.type("invasao")
    await guest.keyboard.press("Enter")
    await terminal.type("depois")
    await screen.expectText("eco: depois")
    expect(await terminal.text()).not.toContain("invasao")
  })

  await test.step("o Enter com que a dona retoma não envia a linha da colega", async () => {
    await giveControl(page, "Duda")
    await takeOver(guest)
    await screen.expectText("eco: depois") // conectada: antes disso, as teclas não vão
    await guest.getByRole("textbox", { name: "Terminal input" }).focus()
    await guest.keyboard.type("pendente")
    await terminal.expectText("pendente")
    await page.getByRole("textbox", { name: "Terminal input" }).focus()
    await page.keyboard.press("Enter")
    await watchingAgain(guest)
    expect(await terminal.text()).not.toContain("eco: pendente")
    await page.keyboard.press("Enter")
    await terminal.expectText("eco: pendente")
  })
  await guest.context().close()
})

test("desligar a regra e a dona sair cortam o controle", async ({ admin, page, browser, newPerson }) => {
  const [ana, duda] = [await newPerson("Ana"), await newPerson("Duda")]
  await makeTeam(admin, [ana, duda])
  const { id } = await ana.createSandbox({ title: "Emprestada" })
  await setSharing(admin, { drive: true })
  await signIn(page, ana)
  await expectConnected(page, "Emprestada")
  const terminal = await openSession(page, "Emprestada", "corte")
  const { guest } = await shareWith(browser, ana, duda, id, "corte", "watch")
  const screen = new TerminalPage(guest)
  await screen.expectText("eco>")

  await test.step("desligada a regra, a colega para de digitar na hora", async () => {
    await giveControl(page, "Duda")
    await takeOver(guest)
    await screen.type("antes")
    await terminal.expectText("eco: antes")
    await setSharing(admin, {})
    await watchingAgain(guest)
    await expect(guest.getByRole("button", { name: "Assumir o controle" })).toHaveCount(0)
  })

  await test.step("a dona fecha a sessão, e ninguém a conduz sozinho", async () => {
    await setSharing(admin, { drive: true })
    await page.reload()
    await terminal.expectText("eco: antes")
    await giveControl(page, "Duda")
    await takeOver(guest)
    await page.goto("about:blank")
    await watchingAgain(guest)
    await expect(guest.getByText("O dono fechou a sessão, e sem ele ninguém a conduz.")).toBeVisible()
  })
  await guest.context().close()
})

test("a tela pergunta pela dona ausente, e sem resposta o controle acaba", async ({ admin, page, browser, newPerson }) => {
  const [ana, duda] = [await newPerson("Ana"), await newPerson("Duda")]
  await makeTeam(admin, [ana, duda])
  const { id } = await ana.createSandbox({ title: "Esquecida" })
  await setSharing(admin, { drive: true })
  await signIn(page, ana)
  await expectConnected(page, "Esquecida")
  const terminal = await openSession(page, "Esquecida", "ausente")
  const { guest } = await shareWith(browser, ana, duda, id, "ausente", "watch")
  const screen = new TerminalPage(guest)
  await screen.expectText("eco>")
  await giveControl(page, "Duda")
  await takeOver(guest)
  await screen.type("com a dona")
  await terminal.expectText("eco: com a dona")
  // O uso de há pouco é enviado ao fim do minuto, e desfaria a ausência: fica preso até a resposta.
  const activity = "**/api/v1/me/login/activity"
  const away = () => page.route(activity, (route) => route.abort())
  const question = page.getByRole("alertdialog", { name: "Você ainda está aí?" })

  await test.step("a dona responde pelo teclado, e a colega continua", async () => {
    await page.getByRole("textbox", { name: "Terminal input" }).focus()
    await away()
    await ageOwner(ana.email, 4.2)
    await expect(question).toContainText("Duda está digitando nesta sessão")
    await expect(question.getByRole("button", { name: "Estou aqui" })).toBeFocused()
    await page.unroute(activity)
    await page.keyboard.press("Enter")
    await expect(question).toBeHidden()
    await page.keyboard.press("Enter") // o segundo Enter não cai no terminal, que retomaria o controle
    await screen.type("ainda comigo")
    await terminal.expectText("eco: ainda comigo")
    await expect(page.getByText("Duda está no controle")).toBeVisible()
  })

  const input = page.getByRole("textbox", { name: "Terminal input" })
  const here = question.getByRole("button", { name: "Estou aqui" })
  const take = question.getByRole("button", { name: "Retomar o controle" })

  await test.step("andar pelos botões conta como uso, e a pergunta espera a escolha", async () => {
    await input.focus()
    await away()
    await ageOwner(ana.email, 4.2)
    await expect(here).toBeFocused()
    await page.keyboard.press("Shift+Tab")
    await ageOwner(ana.email, -4.2) // o uso chegou ao servidor
    await expect(question).toContainText("Se você se afastar")
    await expect(take).toBeFocused()
    await page.keyboard.press("Tab")
    await page.unroute(activity)
    await page.keyboard.press("Enter")
    await expect(question).toBeHidden()
    await expect(input).not.toBeFocused()
  })

  await test.step("sem resposta, a colega volta a só ver e sabe por quê", async () => {
    await guest.getByRole("textbox", { name: "Terminal input" }).focus()
    await guest.keyboard.type("pendente")
    await terminal.expectText("pendente")
    await input.focus()
    await away()
    await ageOwner(ana.email, 4.2)
    await expect(here).toBeFocused()
    await ageOwner(ana.email, 1)
    await expect(guest.getByText("O dono ficou um tempo sem usar a plataforma")).toBeVisible({ timeout: 20_000 })
    await watchingAgain(guest)
    await expect(question).toBeHidden()
    await expect(page.getByText("O controle da sessão voltou para você")).toBeVisible()
    // O foco não volta ao terminal: um Enter enviaria a linha que a colega deixou.
    await expect(page.getByText("Ninguém mais conduz a sessão")).toBeFocused()
    await page.keyboard.press("Enter")
    expect(await terminal.text()).not.toContain("eco: pendente")
  })

  await test.step("retomar pela pergunta também não leva o foco ao terminal", async () => {
    await page.unroute(activity)
    await giveControl(page, "Duda")
    await takeOver(guest)
    await input.focus()
    await away()
    await ageOwner(ana.email, 4.2)
    await expect(here).toBeFocused()
    await page.keyboard.press("Shift+Tab")
    await page.keyboard.press("Enter")
    await watchingAgain(guest)
    await expect(question).toBeHidden()
    await expect(page.getByText("Ninguém mais conduz a sessão")).toBeFocused()
  })
  await guest.context().close()
})

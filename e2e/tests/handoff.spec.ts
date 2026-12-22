import { REPO_URL } from "../support/platform.ts"
import { browserOf, makeTeam } from "../support/sharing.ts"
import { expect, test, type Person } from "../support/test.ts"
import { expectConnected, openSession, posting, sandboxAction, signIn, TerminalPage } from "../support/ui.ts"

/** Uma dona com o trabalho enviado num branch, e a colega de time que vai continuar. */
async function setUp(newPerson: (name: string) => Promise<Person>, admin: Person["api"]) {
  const [ana, bia] = [await newPerson("Ana"), await newPerson("Bia")]
  const team = await makeTeam(admin, [ana, bia])
  for (const person of [ana, bia]) {
    await person.api.send("POST", "/api/v1/connections", {
      provider: "gitlab",
      token: `token-${person.name.toLowerCase()}`,
      repositories: { all: true, only: [] },
    })
  }
  return { ana, bia, team }
}

test("a colega aceita e continua do branch, com o resumo e sem nada mais da dona", async ({ admin, page, browser, newPerson }) => {
  test.setTimeout(240_000)
  const { ana, bia, team } = await setUp(newPerson, admin)
  await ana.api.send("PUT", "/api/v1/secrets/SEGREDO_DA_ANA", { value: "valor-so-da-ana" })
  const { id } = await ana.createSandbox({ title: "Corrigir o total", repoUrl: REPO_URL, teamId: team.id })
  await signIn(page, ana)
  await expectConnected(page, "Corrigir o total")
  const terminal = await openSession(page, "Corrigir o total", "obra")
  await terminal.type("publicar passado-adiante")
  await terminal.expectText("publicado")
  await terminal.type("procurar valor-so-da-ana")
  await terminal.expectText("procura: achou")

  await test.step("a dona oferece pelo menu", async () => {
    await sandboxAction(page, "Corrigir o total", "Passar adiante")
    const dialog = page.getByRole("dialog", { name: "Passar adiante" })
    await expect(dialog.getByText("passado-adiante")).toBeVisible()
    await expect(dialog.getByLabel("Resumo")).toHaveValue(/Corrigir o total[\s\S]*fix: corrigir o total/)
    await dialog.getByLabel("Resumo").fill("Falta somar o frete.")
    await posting(page, /\/handoff$/, () => dialog.getByRole("button", { name: "Oferecer" }).click())
    await expect(dialog.getByText(/Esperando a resposta de Bia, até/)).toBeVisible()
    await page.keyboard.press("Escape")
  })

  const guest = await browserOf(browser, bia)
  await test.step("a colega lê o resumo e aceita", async () => {
    await guest.getByRole("region", { name: "Passadas para você" }).getByRole("button", { name: /Corrigir o total/ }).click()
    const dialog = guest.getByRole("dialog", { name: "Ana quer passar este trabalho para você" })
    await expect(dialog.getByRole("region", { name: "Resumo de Ana" })).toHaveText("Falta somar o frete.")
    await expect(dialog.getByText(/^Fica no time .*, como a de Ana\.$/)).toBeVisible()
    await posting(guest, /\/accept$/, () => dialog.getByRole("button", { name: "Aceitar e criar sandbox" }).click())
  })

  await test.step("a sessão dela começa com o resumo, no commit do branch", async () => {
    const mine = guest.getByRole("button", { name: "Nova sessão em Corrigir o total" })
    await expect(mine).toBeVisible({ timeout: 60_000 })
    await mine.click()
    await expect(guest.getByRole("checkbox", { name: "Começar com o resumo de Ana" })).toBeChecked()
    await posting(guest, /\/sessions$/, () => guest.getByRole("button", { name: "Criar sessão" }).click())
    const screen = new TerminalPage(guest)
    await screen.expectText("Falta somar o frete.")
    await screen.type("ler mudanca.txt")
    await screen.expectText("conteúdo: passado-adiante")
    await screen.type("procurar valor-so-da-ana")
    await screen.expectText("procura: nada")
  })

  await test.step("a sandbox da dona continua só dela, e a oferta acabou", async () => {
    expect((await bia.api.fetch("GET", `/api/v1/sandboxes/${id}/sessions/obra/terminal`)).status()).toBe(404)
    expect((await bia.api.fetch("GET", `/api/v1/sandboxes/${id}/handoff`)).status()).toBe(404)
    const overview = await ana.api.send<{ offer?: object }>("GET", `/api/v1/sandboxes/${id}/handoff`)
    expect(overview.offer).toBeUndefined()
  })
  await guest.context().close()
})

test("o que não foi enviado pede confirmação e não vai", async ({ admin, page, newPerson }) => {
  test.setTimeout(240_000)
  const { ana, bia, team } = await setUp(newPerson, admin)
  await ana.createSandbox({ title: "Com sobra", repoUrl: REPO_URL, teamId: team.id })
  await signIn(page, ana)
  await expectConnected(page, "Com sobra")
  const terminal = await openSession(page, "Com sobra", "obra")
  await terminal.type("publicar com-sobra")
  await terminal.expectText("publicado")
  await terminal.type("guardar rascunho-local")
  await terminal.expectText("guardado: rascunho-local")

  await sandboxAction(page, "Com sobra", "Passar adiante")
  const dialog = page.getByRole("dialog", { name: "Passar adiante" })
  await expect(dialog.getByText("1 arquivo só existe nesta sandbox e não vai.")).toBeVisible()
  await expect(dialog.getByRole("button", { name: "Oferecer" })).toBeDisabled()
  await dialog.getByRole("checkbox", { name: "Passar assim mesmo" }).click()
  await posting(page, /\/handoff$/, () => dialog.getByRole("button", { name: "Oferecer" }).click())

  const { results } = await bia.api.send<{ results: { id: string }[] }>("GET", "/api/v1/handoffs")
  const made = await bia.api.send<{ id: string }>("POST", `/api/v1/handoffs/${results[0].id}/accept`, { teamId: team.id })
  await expect.poll(async () => (await bia.api.sandbox(made.id)).connected, { timeout: 60_000 }).toBe(true)
  await page.context().clearCookies()
  await signIn(page, bia)
  await expect(page.getByRole("button", { name: "Nova sessão em Com sobra" })).toBeVisible({ timeout: 60_000 })
  const screen = await openSession(page, "Com sobra", "minha")
  await screen.type("ler mudanca.txt")
  await screen.expectText("conteúdo: com-sobra")
  await screen.type("ler guardado.txt")
  await screen.expectText("No such file")
})

test("tirar a pessoa do time acaba com a oferta", async ({ admin, page, newPerson }) => {
  const { ana, bia, team } = await setUp(newPerson, admin)
  const { id } = await ana.createSandbox({ title: "Do time", repoUrl: REPO_URL, teamId: team.id })
  const { branch, sent } = await ana.api.send<{ branch: string; sent: string }>("GET", `/api/v1/sandboxes/${id}/changes`)
  const offer = await ana.api.send<{ id: string }>("POST", `/api/v1/sandboxes/${id}/handoff`, {
    email: bia.email,
    branch,
    commit: sent,
    summary: "Falta tudo.",
  })
  await signIn(page, bia)
  const received = page.getByRole("region", { name: "Passadas para você" })
  await expect(received.getByRole("button", { name: /Do time/ })).toBeVisible()

  const { id: biaId } = await bia.api.send<{ id: string }>("GET", "/api/v1/me")
  await admin.send("DELETE", `/api/v1/teams/${team.id}/members/${biaId}`)
  await expect(received).toHaveCount(0, { timeout: 30_000 })
  expect((await bia.api.fetch("POST", `/api/v1/handoffs/${offer.id}/accept`, {})).status()).toBe(404)
  // O endereço do aviso diz o que houve, em vez de um erro.
  await page.goto(`/#/recebida/${offer.id}`)
  await page.reload()
  await expect(page.getByRole("dialog").getByText(/Esta oferta não vale mais/)).toBeVisible()
})

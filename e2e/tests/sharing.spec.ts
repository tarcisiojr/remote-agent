import { browserOf, makeTeam, shareWith, suggest, suggestField } from "../support/sharing.ts"
import { expect, test, type Person } from "../support/test.ts"
import { expectConnected, openSession, signIn, TerminalPage } from "../support/ui.ts"

const watchPath = (shareId: string) => `/api/v1/shared-sessions/${shareId}/terminal`

test("uma colega acompanha a sessão sem digitar, e parar fecha a tela dela", async ({ admin, page, browser, newPerson }) => {
  const [ana, duda] = [await newPerson("Ana"), await newPerson("Duda")]
  await makeTeam(admin, [ana, duda])
  await ana.createSandbox({ title: "Aula" })
  await signIn(page, ana)
  await expectConnected(page, "Aula")
  const terminal = await openSession(page, "Aula", "ao-vivo")
  await terminal.type("antes do convite")

  const panel = page.getByRole("dialog", { name: "Compartilhar sessão" })
  await test.step("a dona convida pelo cabeçalho", async () => {
    await page.getByRole("button", { name: "Compartilhar", exact: true }).click()
    await expect(panel.getByText(/Senhas, códigos de login e chaves/)).toBeVisible()
    await panel.getByLabel("Quem pode acompanhar").click()
    await page.getByRole("option", { name: "Duda", exact: true }).click()
    await panel.getByRole("button", { name: "Compartilhar", exact: true }).click()
    await expect(panel.getByRole("button", { name: "Parar de compartilhar com Duda" })).toBeVisible()
    await page.keyboard.press("Escape")
  })

  const guest = await browserOf(browser, duda)
  const screen = new TerminalPage(guest)
  await test.step("a colega vê ao vivo, no tamanho da tela da dona", async () => {
    await guest.getByRole("button", { name: /Aula.*Ana, até/ }).click()
    await expect(guest.getByText(/Você está acompanhando a sessão de Ana\. Só leitura, até/)).toBeVisible()
    await screen.expectText("eco: antes do convite")
    await terminal.type("durante")
    await screen.expectText("eco: durante")
    expect(await screen.screen.locator("> div").count()).toBe(await terminal.screen.locator("> div").count())
  })

  await test.step("a dona sabe que ela está vendo", async () => {
    await expect(page.getByRole("button", { name: "Compartilhar: Duda está acompanhando" })).toBeVisible()
  })

  await test.step("teclar na tela da colega não chega à sessão", async () => {
    await guest.getByRole("region", { name: "Tela da sessão, só para ver" }).click()
    await guest.keyboard.type("invasao")
    await guest.keyboard.press("Enter")
    await terminal.type("depois")
    await screen.expectText("eco: depois")
    expect(await terminal.text()).not.toContain("invasao")
  })

  await test.step("parar fecha a tela dela com o motivo, e o endereço não abre mais", async () => {
    await page.getByRole("button", { name: /^Compartilhar/ }).click()
    await panel.getByRole("button", { name: "Parar de compartilhar com Duda" }).click()
    await expect(guest.getByText("Seu acesso acabou")).toBeVisible({ timeout: 5_000 })
    await expect(guest.getByText("Compartilhadas comigo")).toHaveCount(0)
    await terminal.type("sozinha")
    await terminal.expectText("eco: sozinha")
  })
  await guest.context().close()
})

test("o convite só abre a tela, e só para quem o recebeu", async ({ admin, newPerson }) => {
  const [ana, duda, bia, gil] = [
    await newPerson("Ana"),
    await newPerson("Duda"),
    await newPerson("Bia"),
    await newPerson("Gil", "admin"),
  ]
  const team = await makeTeam(admin, [ana, duda, gil], [bia])
  const { id } = await ana.createSandbox({ title: "Fechada" })
  const base = `/api/v1/sandboxes/${id}`
  await ana.api.send("POST", `${base}/sessions`, { name: "s1" })
  await expect.poll(async () => (await ana.api.sandbox(id)).sessions.map((s) => s.name)).toContain("s1")
  const invite = (body: object) => ana.api.fetch("POST", `${base}/sessions/s1/shares`, { seconds: 600, ...body })

  const { shares } = (await (await invite({ email: duda.email })).json()) as { shares: { id: string }[] }
  const share = shares[0].id
  const status = async (person: Person, method: string, path: string, body?: unknown) =>
    (await person.api.fetch(method, path, body)).status()

  for (const person of [duda, bia, gil]) {
    for (const [method, path, body] of [
      ["GET", `${base}/sessions/s1/terminal`],
      ["GET", `${base}/changes`],
      ["POST", `${base}/sessions`, { name: "invasora" }],
      ["DELETE", `${base}/sessions/s1`],
      ["POST", `${base}/uploads?name=x.txt`, "x"],
      ["POST", `${base}/previews`, { port: 8080 }],
      ["GET", `${base}/sessions/s1/shares`],
      ["POST", `${base}/sessions/s1/shares`, { email: bia.email, seconds: 600 }],
      ["DELETE", `${base}/shares/${share}`],
    ] as const) {
      expect(await status(person, method, path, body), `${person.name} em ${method} ${path}`).toBe(404)
    }
  }
  // Sem WebSocket, quem recebeu ouve que a rota é um; os demais, que ela não existe.
  expect(await status(duda, "GET", watchPath(share))).toBe(426)
  for (const person of [ana, bia, gil]) {
    expect(await status(person, "GET", watchPath(share)), person.name).toBe(404)
  }

  // Quem administra só entra convidado pelo nome, e o convite só abre a tela.
  const invited = async (body: object) =>
    ((await (await invite(body)).json()) as { shares: { id: string; email: string }[] }).shares
  expect((await invited({ teamId: team.id })).map((s) => s.email)).not.toContain(gil.email)
  const [own] = await invited({ email: gil.email })
  expect(await status(gil, "GET", watchPath(own.id))).toBe(426)
  expect(await status(gil, "GET", `${base}/sessions/s1/terminal`)).toBe(404)
})

test("tirar a pessoa do time fecha a tela dela", async ({ admin, browser, newPerson }) => {
  const [ana, duda] = [await newPerson("Ana"), await newPerson("Duda")]
  const team = await makeTeam(admin, [ana, duda])
  const { id } = await ana.createSandbox({ title: "Do time" })
  await ana.api.send("POST", `/api/v1/sandboxes/${id}/sessions`, { name: "s1" })
  await expect.poll(async () => (await ana.api.sandbox(id)).sessions.map((s) => s.name)).toContain("s1")
  const { shares } = await ana.api.send<{ shares: { id: string; userId: string }[] }>(
    "POST",
    `/api/v1/sandboxes/${id}/sessions/s1/shares`,
    { teamId: team.id, seconds: 600 }
  )

  // Pelo link do aviso, ainda sem login: depois de entrar, é a sessão que abre.
  const guest = await (await browser.newContext()).newPage()
  await guest.goto(`/#/compartilhada/${shares[0].id}`)
  await guest.getByLabel("E-mail").fill(duda.email)
  await guest.getByLabel("Senha", { exact: true }).fill(duda.password)
  await guest.getByRole("button", { name: "Entrar", exact: true }).click()
  await new TerminalPage(guest).expectText("eco>")
  await admin.send("DELETE", `/api/v1/teams/${team.id}/members/${shares[0].userId}`)
  await expect(guest.getByText("Seu acesso acabou")).toBeVisible({ timeout: 5_000 })
  await guest.reload()
  await expect(guest.getByRole("button", { name: "Configurações" })).toBeVisible()
  await expect(guest.getByText("Compartilhadas comigo")).toHaveCount(0)
  await guest.context().close()
})

test("sem saber do agente, só dá para copiar; recusar, retirar e parar encerram", async ({ admin, page, browser, newPerson, context }) => {
  const [ana, duda] = [await newPerson("Ana"), await newPerson("Duda")]
  await makeTeam(admin, [ana, duda])
  const { id } = await ana.createSandbox({ title: "Outro agente" })
  await context.grantPermissions(["clipboard-read", "clipboard-write"])
  await signIn(page, ana)
  await expectConnected(page, "Outro agente")
  const terminal = await openSession(page, "Outro agente", "par")
  const { guest, shareId } = await shareWith(browser, ana, duda, id, "par", "suggest")
  const panel = page.getByRole("dialog", { name: "Sugestões para o agente" })
  const openPanel = () => page.getByRole("button", { name: "Sugestões (1)" }).click()

  await test.step("o painel só oferece copiar", async () => {
    await suggest(guest, "copie isto")
    await openPanel()
    await expect(panel.getByText(/Copie e cole no terminal/)).toBeVisible()
    await expect(panel.getByRole("button", { name: /^Aceitar/ })).toHaveCount(0)
    await panel.getByRole("button", { name: "Copiar a sugestão de Duda" }).click()
    await expect(guest.getByText(/Ana copiou o texto/).last()).toBeVisible()
    expect(await page.evaluate(() => navigator.clipboard.readText())).toBe("Sugestão de Duda: copie isto")
  })

  await test.step("recusada ou retirada, sai do painel", async () => {
    await suggest(guest, "recuse isto")
    await openPanel()
    await panel.getByRole("button", { name: "Recusar a sugestão de Duda" }).click()
    await expect(guest.getByText(/Ana recusou/).last()).toBeVisible()
    await suggest(guest, "retire isto")
    await expect(page.getByRole("button", { name: "Sugestões (1)" })).toBeVisible()
    await guest.getByRole("button", { name: "Retirar", exact: true }).click()
    await expect(page.getByRole("button", { name: /^Sugestões/ })).toHaveCount(0)
  })

  const send = () => duda.api.fetch("POST", `/api/v1/shared-sessions/${shareId}/suggestions`, { text: "por fora" })
  await test.step("só para ver, o campo some e a rota recusa", async () => {
    await page.getByRole("button", { name: /^Compartilhar/ }).click()
    const invites = page.getByRole("dialog", { name: "Compartilhar sessão" })
    await invites.getByRole("button", { name: "Deixar Duda só ver" }).click()
    await expect(invites.getByRole("button", { name: "Deixar Duda sugerir" })).toBeVisible()
    expect((await send()).status()).toBe(403)
    await expect(suggestField(guest)).toHaveCount(0)
    await expect(guest.getByText(/Só leitura, até/)).toBeVisible()
    await invites.getByRole("button", { name: "Parar de compartilhar com Duda" }).click()
    await expect(guest.getByText("Seu acesso acabou")).toBeVisible()
    expect((await send()).status()).toBe(404)
  })
  await terminal.type("fim")
  await terminal.expectText("eco: fim")
  expect(await terminal.text()).not.toMatch(/copie isto|recuse isto|retire isto|por fora/)
  await guest.context().close()
})

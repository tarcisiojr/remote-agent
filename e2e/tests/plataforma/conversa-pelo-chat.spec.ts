import { randomBytes } from "node:crypto"

import type { Api } from "../../support/api.ts"
import { newGoogleChatApp, newSlackApp, nextMessage, sentTo } from "../../support/conversa.ts"
import { expect, test } from "../../support/test.ts"
import { expectConnected, openSection, openSession, signIn, TerminalPage } from "../../support/ui.ts"

const CLAUDE = { agent: "Claude Code", prompt: "claude>" }

async function letContentOut(admin: Api, chatContent?: boolean) {
  const { name, policy } = await admin.send<{ name: string; policy: { sharing?: object } }>("GET", "/api/v1/organization")
  await admin.send("PUT", "/api/v1/organization", { name, policy: { ...policy, sharing: { ...policy.sharing, chatContent } } })
}

// Os canais, a regra e o agente valem para a plataforma inteira: o fim os devolve.
test.describe("conversa pelo chat", () => {
  test.describe.configure({ mode: "default" })
  test.beforeAll(({ admin }) => admin.send("PUT", "/api/v1/agents", { enabled: ["eco", "claude"], default: "eco" }))
  test.afterAll(({ admin }) => admin.send("PUT", "/api/v1/agents", { enabled: ["eco"], default: "eco" }))
  test.afterEach(async ({ admin }) => {
    await letContentOut(admin)
    for (const service of ["slack", "google-chat"]) await admin.fetch("DELETE", `/api/v1/chat/channels/${service}`)
  })

  test("a dona conversa com o agente pelo Slack, e o chat nunca responde a um pedido de permissão", async ({
    admin,
    page,
    browser,
    newPerson,
  }) => {
    test.setTimeout(180_000)
    const [boss, ana] = [await newPerson("Gil", "admin"), await newPerson("Ana")]
    const title = `Frete ${randomBytes(3).toString("hex")}`
    const slack = newSlackApp()
    const [dm, stranger] = [slack.account(), slack.account()]
    const { id } = await ana.createSandbox({ title })

    await test.step("quem administra liga o canal, e o segredo não volta", async () => {
      const context = await browser.newContext()
      const settings = await context.newPage()
      await signIn(settings, boss)
      await openSection(settings, "Chat")
      await settings.getByLabel("Signing Secret").fill(slack.signingSecret)
      await settings.getByLabel("Token do bot").fill(slack.botToken)
      await settings.getByRole("button", { name: "Conferir e ligar" }).first().click()
      await expect(settings.getByText("App agentes (Acme). Ninguém ligou a conta ainda.")).toBeVisible()
      await expect(settings.getByText("Nenhuma mensagem recebida")).toBeVisible()
      const channels = await (await boss.api.fetch("GET", "/api/v1/chat/channels")).text()
      expect(channels).not.toContain(slack.signingSecret)
      expect(channels).not.toContain(slack.botToken)
      await context.close()
    })

    await signIn(page, ana)
    let seen = 0
    await test.step("a pessoa prova que a conta é dela com o código, que serve uma vez", async () => {
      await openSection(page, "Avisos")
      await page.getByRole("button", { name: "Ligar conta" }).click()
      const code = (await page.getByText(/^[0-9A-Z]{5}-[0-9A-Z]{5}$/).textContent())!
      expect(await slack.say(dm, code, { secret: "outro" })).toBe(401)
      expect(await slack.say(dm, code)).toBe(200)
      expect((await nextMessage(dm.channel, seen++)).text).toContain(ana.email)
      await expect(page.getByText(/^Conta ligada.*\(ID /)).toBeVisible()
      expect(await slack.say(stranger, code)).toBe(200)
      expect((await nextMessage(stranger.channel, 0)).text).not.toContain(ana.email)
    })

    let thread = ""
    let link = ""
    await test.step("de fábrica, o aviso leva só o link, e a resposta não chega", async () => {
      await page.goto("/")
      await expectConnected(page, title)
      const terminal = await openSession(page, title, "par", CLAUDE)
      await terminal.type("pedir")
      await terminal.expectText("permitir>")
      await page.goto("about:blank") // quem está vendo a sessão não recebe o aviso
      const told = await nextMessage(dm.channel, seen++)
      expect(told.text).toContain("O agente pede permissão")
      expect(told.text).not.toContain("make")
      link = /<(http[^|>]+)\|Abrir a sessão>/.exec(told.text)![1].replaceAll("&amp;", "&")
      thread = told.thread
      await slack.say(dm, "sim", { thread })
      expect((await nextMessage(dm.channel, seen++)).text).toContain("não deixam conversar")
    })

    await letContentOut(admin, true)
    const terminal = new TerminalPage(page)
    await test.step("com a regra ligada, a permissão aberta continua só na sessão", async () => {
      for (const text of ["1", "sim"]) {
        await slack.say(dm, text, { thread })
        expect((await nextMessage(dm.channel, seen++)).text).toContain("só pode ser dada na sessão")
      }
      await page.goto(link)
      await terminal.expectText("permitir>")
      expect(await terminal.text()).not.toContain("respondido:")
      // Só a tecla: num menu ela já responde, e o que viesse depois contaria como rascunho.
      await terminal.type("")
      await terminal.expectText("respondido:")
      // O estado da sessão chega à plataforma pouco depois de aparecer no terminal.
      const input = async () => (await ana.api.sandbox(id)).sessions[0].input
      await expect.poll(input, { message: "o agente volta a esperar uma instrução" }).toBe("ready")
    })

    await test.step("a mensagem chega uma vez, e a resposta volta ao fio sem mencionar ninguém", async () => {
      const event = `Ev${randomBytes(5).toString("hex")}`
      const text = "contar &lt;!channel&gt; frete corrigido"
      // O Slack repete a entrega quando acha que ela falhou.
      expect(await slack.say(dm, text, { thread, event })).toBe(200)
      expect(await slack.say(dm, text, { thread, event })).toBe(200)
      expect((await nextMessage(dm.channel, seen++)).text).toContain("Entregue")
      const answer = await nextMessage(dm.channel, seen++)
      expect(answer.thread).toBe(thread)
      expect(answer.text).toContain("> &lt;!channel&gt; frete corrigido")
      await terminal.expectText("claude> Mensagem pelo Slack: contar <!channel> frete corrigido")
      expect((await terminal.text()).split("Mensagem pelo Slack").length - 1).toBe(1)
    })

    await test.step("outra pessoa não fala com o agente, nem no mesmo fio", async () => {
      const before = (await sentTo(stranger.channel)).length
      await slack.say({ user: stranger.user, channel: dm.channel }, "contar invasão", { thread })
      await slack.say(stranger, "contar invasão", { thread })
      await nextMessage(stranger.channel, before)
      expect(await terminal.text()).not.toContain("invasão")
      seen = (await sentTo(dm.channel)).length
    })

    await test.step("silenciar para os avisos, e a auditoria diz quem mandou, sem o texto", async () => {
      await slack.say(dm, "silenciar", { thread })
      expect((await nextMessage(dm.channel, seen++)).text).toContain("Não aviso mais")
      const { results } = await admin.send<{ results: { action: string; target: string }[] }>("GET", "/api/v1/audit?_limit=200")
      const chat = results.filter((e) => e.target === id && e.action.startsWith("chat."))
      expect(chat.map((e) => e.action).sort()).toEqual(["chat.message", "chat.mute"])
      expect(JSON.stringify(results)).not.toContain("frete corrigido")
    })

    await test.step("desligada a conta, a conversa acaba", async () => {
      await page.goto("/")
      await openSection(page, "Avisos")
      await page.getByRole("button", { name: "Desligar a conta do Slack" }).click()
      await page.getByRole("alertdialog").getByRole("button", { name: "Desligar" }).click()
      await expect(page.getByText("Conta não ligada")).toBeVisible()
      await slack.say(dm, "contar depois", { thread })
      expect((await nextMessage(dm.channel, seen++)).text).not.toContain("Entregue")
    })
  })

  test("o Google Chat liga a conta só com o token do Google para este endereço", async ({ admin, person }) => {
    const google = await newGoogleChatApp()
    const dm = google.account()
    await admin.send("PUT", "/api/v1/chat/channels/google-chat", { enabled: true, secrets: { serviceAccount: google.serviceAccount } })
    const { code } = await person.api.send<{ code: string }>("POST", "/api/v1/chat/accounts/google-chat/code")
    expect(await google.say(dm, code, { audience: "https://outro.example.com" })).toBe(401)
    expect(await google.say(dm, code)).toBe(200)
    expect((await nextMessage(dm.space, 0)).text).toContain(person.email)
    await google.say(dm, "sessões")
    expect((await nextMessage(dm.space, 1)).text).toContain("Nenhuma sessão sua espera por você")
    const { items } = await person.api.send<{ items: { service: string; linked: boolean }[] }>("GET", "/api/v1/chat/accounts")
    expect(items).toMatchObject([{ service: "google-chat", linked: true }])
  })
})

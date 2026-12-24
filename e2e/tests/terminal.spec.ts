import type { Page } from "@playwright/test"

import { expect, test } from "../support/test.ts"
import { expectConnected, openSession, TerminalPage } from "../support/ui.ts"

/** Segura as próximas conexões do terminal até alguém soltar, como uma rede lenta. */
async function holdTerminal(page: Page) {
  let release = () => {}
  const released = new Promise<void>((resolve) => (release = resolve))
  const drops: (() => Promise<void>)[] = []
  let connections = 0
  await page.routeWebSocket(/\/sessions\/[^/]+\/terminal/, async (ws) => {
    connections++
    drops.push(() => ws.close({ code: 1013, reason: "teste" }))
    await released
    ws.connectToServer()
  })
  return { release, connections: () => connections, drop: () => drops.at(-1)!() }
}

test("o que se digita antes de o terminal conectar chega inteiro e na ordem", async ({ app, person }) => {
  await person.createSandbox({ title: "Pressa" })
  await expectConnected(app, "Pressa")
  await openSession(app, "Pressa", "rapida")

  const network = await holdTerminal(app)
  await app.reload()
  const strip = app.getByRole("status").filter({ hasText: "Conectando ao terminal" })
  await expect(strip).toBeVisible()
  await expect.poll(network.connections).toBe(1)
  await app.keyboard.type("primeira")
  await app.keyboard.press("Enter")
  await app.keyboard.type("segunda")
  await app.keyboard.press("Enter")
  await expect(strip).not.toContainText("não será enviado")
  network.release()

  const terminal = new TerminalPage(app)
  await terminal.expectText("eco: primeira")
  await terminal.expectText("eco: segunda")
  await expect(strip).toHaveCount(0)
})

test("numa reconexão, o Enter dado às cegas não chega ao agente", async ({ app, person }) => {
  await person.createSandbox({ title: "Queda" })
  await expectConnected(app, "Queda")
  await openSession(app, "Queda", "caiu")

  const network = await holdTerminal(app)
  await app.reload()
  await expect.poll(network.connections).toBe(1)
  await network.drop()
  await expect(app.getByText(/Conexão perdida.*O que for digitado até lá não será enviado/)).toBeVisible()
  await app.keyboard.type("as cegas")
  await app.keyboard.press("Enter")
  await expect.poll(network.connections).toBe(2)
  await expect(app.getByText(/Conectando ao terminal.*O que for digitado até lá não será enviado/)).toBeVisible()
  await app.keyboard.press("Enter")
  network.release()

  const terminal = new TerminalPage(app)
  await terminal.type("voltei")
  await terminal.expectText("eco: voltei")
  // Uma resposta só: nem o texto chegou, nem um Enter sozinho, que o eco também responderia.
  expect((await terminal.text()).match(/eco:/g)).toHaveLength(1)
})

test("o que foi digitado sem resposta antes da queda é avisado, e não chega depois", async ({ app, person }) => {
  await person.createSandbox({ title: "Emudece" })
  await expectConnected(app, "Emudece")
  await openSession(app, "Emudece", "muda")

  // Um Relay que trava: a conexão segue aberta, e nada mais passa por ela.
  let mute = false
  let typed = 0
  let drop = () => Promise.resolve()
  await app.routeWebSocket(/\/sessions\/[^/]+\/terminal/, (ws) => {
    const server = ws.connectToServer()
    ws.onMessage((data) => void (mute ? typed++ : server.send(data)))
    server.onMessage((data) => void (mute || ws.send(data)))
    drop = () => ws.close({ code: 1012, reason: "teste" })
  })
  await app.reload()
  const terminal = new TerminalPage(app)
  await terminal.type("antes")
  await terminal.expectText("eco: antes")

  mute = true
  await app.keyboard.type("perdida")
  await app.keyboard.press("Enter")
  await expect.poll(() => typed).toBeGreaterThan(0)
  await drop()
  await expect(app.getByText(/Conexão perdida.*A última digitação pode não ter chegado/)).toBeVisible()
  mute = false

  await expect(app.getByText(/Conexão perdida|Conectando ao terminal/)).toHaveCount(0, { timeout: 30_000 })
  await terminal.type("depois")
  await terminal.expectText("eco: depois")
  expect(await terminal.text()).not.toContain("perdida")
})

test("a lista que vem sem a sessão por um instante não fecha o terminal", async ({ app, person }) => {
  await person.createSandbox({ title: "Oscila" })
  await expectConnected(app, "Oscila")
  const terminal = await openSession(app, "Oscila", "firme")
  await expect(app.locator('li[data-session-key$="/firme"]')).toBeVisible()

  // O que a plataforma responde enquanto a sandbox reconecta, ou o Relay não atende.
  let empty = 0
  await app.route(/\/api\/v1\/sandboxes(\?|$)/, async (route) => {
    if (route.request().method() !== "GET" || empty >= 2) return route.fallback()
    const response = await route.fetch()
    const body = await response.json()
    for (const sandbox of body.results) Object.assign(sandbox, { connected: false, sessions: [] })
    empty++
    await route.fulfill({ response, json: body })
  })
  await expect(app.locator('li[data-session-key$="/firme"]')).toHaveCount(0)
  // Sem buscar o foco: é o mesmo terminal, e as teclas continuam chegando a ele.
  await app.keyboard.type("continuo aqui")
  await app.keyboard.press("Enter")
  await terminal.expectText("eco: continuo aqui")
  await expect(app.locator('li[data-session-key$="/firme"]')).toBeVisible()
  await app.keyboard.type("e agora")
  await app.keyboard.press("Enter")
  await terminal.expectText("eco: e agora")
})

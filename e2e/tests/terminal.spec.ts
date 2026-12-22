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

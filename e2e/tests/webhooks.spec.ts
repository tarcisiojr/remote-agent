import { randomUUID } from "node:crypto"
import { join } from "node:path"
import { pathToFileURL } from "node:url"

import { Api } from "../support/api.ts"
import { startClosedPlatform } from "../support/closed-platform.ts"
import { ROOT } from "../support/compose.ts"
import { logsOf } from "../support/docker.ts"
import { adminPassword, platform } from "../support/platform.ts"
import { receivedByHook } from "../support/scm.ts"
import { expect, test } from "../support/test.ts"
import { expectConnected, openSession, sandboxAction } from "../support/ui.ts"

type Verify = (secret: string, headers: Record<string, string>, body: Buffer) => void

/** A conferência do exemplo publicado: se ele não aceita, o de ninguém aceita. */
const { verify } = (await import(pathToFileURL(join(ROOT, "examples/webhooks/receptor.mjs")).href)) as { verify: Verify }

const ON = { enabled: true, hosts: [] }

test("o webhook criado na tela entrega eventos assinados, sem o texto das sessões", async ({ app, admin, person }) => {
  await admin.send("PUT", "/api/v1/webhook-policy", ON)
  await person.createSandbox({ title: "Carrinho" })
  await expectConnected(app, "Carrinho")
  const typed = "senha-digitada-no-terminal"
  const terminal = await openSession(app, "Carrinho", "revisao")
  await terminal.type(typed)

  const name = `instavel-${randomUUID()}`
  await app.getByRole("button", { name: "Configurações" }).click()
  await app.getByRole("button", { name: "Webhooks", exact: true }).click()
  await app.getByRole("button", { name: "Novo webhook" }).click()
  await app.getByLabel("Nome").fill("CI")
  await app.getByLabel("Endereço").fill(`https://git.example.com/hooks/${name}`)
  await app.getByRole("checkbox", { name: "Uma sandbox foi suspensa" }).click()
  await app.getByRole("button", { name: "Criar webhook" }).click()
  const secret = await app.getByRole("alert").filter({ hasText: "Webhook CI criado" }).locator("code").innerText()
  expect(secret).toMatch(/^whsec_/)
  await app.getByRole("button", { name: "Já copiei" }).click()

  // O destino recusa o primeiro pedido; o reenvio leva o mesmo id.
  await app.getByRole("button", { name: /^CI/ }).click()
  await app.getByRole("button", { name: "Enviar teste" }).click()
  await app.getByRole("button", { name: /^falhou.*O destino recusou \(500\)/ }).click()
  await app.getByRole("button", { name: "Reenviar" }).click()
  await expect(app.getByRole("button", { name: /^entregue.*Teste/ })).toBeVisible()
  const pings = await receivedByHook(name)
  expect(pings).toHaveLength(2)
  expect(pings[0].headers["webhook-id"]).toBe(pings[1].headers["webhook-id"])

  await sandboxAction(app, "Carrinho", "Suspender")
  await expect(app.getByRole("button", { name: /^entregue.*Uma sandbox foi suspensa/ })).toBeVisible({ timeout: 60_000 })
  const sent = await receivedByHook(name)
  expect(sent).toHaveLength(3)
  for (const { headers, body } of sent) {
    verify(secret, headers, Buffer.from(body))
    expect(() => verify(secret, headers, Buffer.from(`${body} `))).toThrow("assinatura inválida")
  }
  const event = JSON.parse(sent[2].body)
  expect(event).toMatchObject({ type: "sandbox.suspended", data: { sandbox: { title: "Carrinho", state: "suspended" } } })

  // O que se digitou não vai no corpo, e o segredo não sai em lugar nenhum.
  const audit = JSON.stringify(await admin.send("GET", "/api/v1/audit?_limit=200"))
  expect(audit).toContain("webhook.create")
  expect(sent.map((d) => d.body).join()).not.toContain(typed)
  for (const text of [audit, await logsOf(`${platform.run}-controlplane-1`), await app.content()]) {
    expect(text).not.toContain(secret)
  }
})

test("sem a rede liberada pela instalação, o mesmo destino é recusado", async ({ admin, person }) => {
  const name = randomUUID()
  const url = `https://git.example.com/hooks/${name}`
  const hook = { name: "Interno", url, scope: "personal", events: ["task.failed"] }
  /** Cria o webhook, envia um teste e devolve como ele acabou. */
  const ping = async (api: Api) => {
    const { id } = await api.send<{ id: string }>("POST", "/api/v1/webhooks", hook)
    await api.send("POST", `/api/v1/webhooks/${id}/ping`)
    const last = async () => {
      const path = `/api/v1/webhooks/${id}/deliveries`
      return (await api.send<{ results: { status: string; error?: string }[] }>("GET", path)).results[0]
    }
    await expect.poll(async () => (await last()).status).not.toBe("pending")
    return last()
  }

  const closed = await startClosedPlatform()
  try {
    await expect
      .poll(() => fetch(`${closed.url}/api/healthz`).then((r) => r.ok, () => false), { timeout: 60_000 })
      .toBe(true)
    const outside = await Api.login(platform.admin.email, platform.admin.firstPassword, adminPassword, closed.url)
    await outside.send("PUT", "/api/v1/webhook-policy", ON)
    expect(await ping(outside)).toMatchObject({ status: "failed", error: "address" })
    expect(await receivedByHook(name)).toEqual([])
    await outside.close()
  } finally {
    await closed.stop()
  }

  await admin.send("PUT", "/api/v1/webhook-policy", ON)
  expect(await ping(person.api)).toMatchObject({ status: "delivered" })
  expect(await receivedByHook(name)).toHaveLength(1)
})

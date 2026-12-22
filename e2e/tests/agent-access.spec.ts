import { accessWith, containerOf, firstCredential, renewWith, tokenOf } from "../support/access.ts"
import { docker, logsOf } from "../support/docker.ts"
import { platform, REPO_URL } from "../support/platform.ts"
import { expect, test } from "../support/test.ts"
import { expectConnected, openSession, sandboxAction, sandboxHeading } from "../support/ui.ts"

// A validade é a menor aceita, 1 min (platform/compose.yml), mais 30 s de tolerância.
const EXPIRED = 120_000
const REFUSED = { tools: 401, git: 401 }

test("o acesso vence e se renova com o terminal aberto, e volta depois de suspensa", async ({ app, person }) => {
  test.setTimeout(420_000)
  await person.api.send("POST", "/api/v1/connections", {
    provider: "gitlab",
    token: "token-ana",
    repositories: { all: true, only: [] },
  })
  const sandbox = await person.createSandbox({ title: "Longa", repoUrl: REPO_URL })
  await expectConnected(app, "Longa")
  const terminal = await openSession(app, "Longa", "obra")
  const container = await containerOf(sandbox.id)
  const first = await tokenOf(sandbox.id)
  expect(await accessWith(container, first)).toEqual({ tools: 200, git: 200 })

  await test.step("o processo aberto antes da troca continua com o git e as ferramentas", async () => {
    await expect.poll(() => accessWith(container, first), { timeout: EXPIRED, intervals: [3000] }).toEqual(REFUSED)
    await terminal.type("buscar")
    await terminal.expectText("busca concluída")
    await terminal.type("ferramentas")
    await terminal.expectText("ferramentas: 200")
    expect(await person.api.sandbox(sandbox.id)).toMatchObject({ state: "running", connected: true })
  })

  await test.step("suspensa até o token vencer, ela volta no mesmo container", async () => {
    const last = await tokenOf(sandbox.id)
    await sandboxAction(app, "Longa", "Suspender")
    await expect(sandboxHeading(app, "Longa")).toHaveText(/suspensa$/, { timeout: 60_000 })
    const other = await containerOf((await person.createSandbox({ title: "Vizinha" })).id)
    // Suspender corta na hora, antes de vencer.
    expect(await accessWith(other, last)).toEqual(REFUSED)
    await new Promise((done) => setTimeout(done, 95_000))
    await sandboxAction(app, "Longa", "Retomar")
    await expectConnected(app, "Longa")
    expect(await containerOf(sandbox.id)).toBe(container)
    const again = await openSession(app, "Longa", "depois")
    await again.type("buscar")
    await again.expectText("busca concluída")
  })

  for (const service of ["relay", "controlplane"]) {
    const logs = await logsOf(`${platform.run}-${service}-1`)
    expect(logs).not.toContain(first)
    expect(logs).not.toContain(await firstCredential(sandbox.id))
  }
})

test("apagada a sandbox, o que ela tinha não serve a mais ninguém", async ({ person }) => {
  const [sandbox, thief] = [await person.createSandbox({ title: "Apagada" }), await person.createSandbox({ title: "Outra" })]
  const from = await containerOf(thief.id)
  const [token, credential] = [await tokenOf(sandbox.id), await firstCredential(sandbox.id)]
  expect((await accessWith(from, token)).tools).toBe(200)

  await person.api.send("DELETE", `/api/v1/sandboxes/${sandbox.id}`)
  await expect.poll(async () => (await person.api.fetch("GET", `/api/v1/sandboxes/${sandbox.id}`)).status()).toBe(404)
  expect(await accessWith(from, token)).toEqual(REFUSED)
  expect(await renewWith(from, credential)).toBe(403)
  expect((await person.api.sandbox(thief.id)).connected).toBe(true)
})

test("uma credencial copiada derruba o acesso, e retomar devolve a sandbox ao dono", async ({ app, person }) => {
  test.setTimeout(240_000)
  const sandbox = await person.createSandbox({ title: "Copiada" })
  const from = await containerOf((await person.createSandbox({ title: "Intrusa" })).id)
  await expectConnected(app, "Copiada")
  const [container, copied, token] = [await containerOf(sandbox.id), await firstCredential(sandbox.id), await tokenOf(sandbox.id)]
  // Com a segunda renovação, a do ambiente fica para trás.
  await expect.poll(() => tokenOf(sandbox.id), { timeout: EXPIRED, intervals: [2000] }).not.toBe(token)

  expect(await renewWith(from, copied)).toBe(403)
  await expect(sandboxHeading(app, "Copiada")).toHaveText(/suspensa$/, { timeout: 60_000 })
  await expect(app.getByText("Uma credencial antiga desta sandbox foi usada de novo")).toBeVisible()

  await sandboxAction(app, "Copiada", "Retomar")
  await expectConnected(app, "Copiada")
  expect(await containerOf(sandbox.id)).not.toBe(container)
  expect(await firstCredential(sandbox.id)).not.toBe(copied)
  // A cópia não serve mais nem para derrubar a sandbox de novo.
  for (let i = 0; i < 5; i++) expect(await renewWith(from, copied)).toBe(403)
  const fresh = await tokenOf(sandbox.id)
  await expect.poll(() => tokenOf(sandbox.id), { timeout: EXPIRED, intervals: [2000] }).not.toBe(fresh)
  expect(await person.api.sandbox(sandbox.id)).toMatchObject({ state: "running", connected: true })
})

test("a sandbox que não guarda a credencial nova avisa o dono e continua ligada", async ({ app, person }) => {
  test.setTimeout(420_000)
  const sandbox = await person.createSandbox({ title: "Emperrada" })
  await expectConnected(app, "Emperrada")
  await openSession(app, "Emperrada", "obra") // sem terminal, ela seria suspensa por ociosidade
  const container = await containerOf(sandbox.id)
  const warning = app.getByText("Esta sandbox não está guardando a credencial nova")
  const mode = (bits: string) => docker("exec", container, "sh", "-c", `chmod ${bits} "$AGENTD_STATE_DIR/agentd"`)

  await mode("500")
  await expect(warning).toBeVisible({ timeout: 2 * EXPIRED })
  expect(await person.api.sandbox(sandbox.id)).toMatchObject({ state: "running", connected: true })

  await mode("700")
  await expect(warning).toBeHidden({ timeout: 2 * EXPIRED })
  expect(await person.api.sandbox(sandbox.id)).toMatchObject({ state: "running", connected: true })
})

import { execFile } from "node:child_process"
import { randomBytes } from "node:crypto"
import { readFileSync, writeFileSync } from "node:fs"
import { join } from "node:path"
import { promisify } from "node:util"

import { containerOf, tokenOf } from "../../support/access.ts"
import { Api } from "../../support/api.ts"
import { composeCommand, ROOT } from "../../support/compose.ts"
import { docker } from "../../support/docker.ts"
import { platform, REPO_URL } from "../../support/platform.ts"
import { expect, test } from "../../support/test.ts"
import { expectConnected, openSession } from "../../support/ui.ts"

interface Trigger {
  id: string
  webhookUrl: string
  secret: string
}

const file = join(platform.dir, ".env")

/** Muda o .env e recria os serviços na ordem do guia: o Relay antes. */
async function apply(change: (env: string) => string) {
  writeFileSync(file, change(readFileSync(file, "utf8")))
  for (const service of ["relay", "controlplane"]) {
    const command = composeCommand(platform.run, file, ["up", "-d", "--no-build", "--no-deps", "--wait", service])
    await promisify(execFile)("docker", command.args, { cwd: ROOT, env: { ...process.env, ...command.env } })
  }
  // O nginx guarda o endereço do control plane de quando subiu.
  await docker("restart", `${platform.run}-web-1`)
  await expect
    .poll(() => fetch(`${platform.url}/api/healthz`).then((r) => r.ok, () => false), { timeout: 60_000 })
    .toBe(true)
}

test("troca a chave com sandboxes ligadas e suspensas, sem recusar webhook", async ({ app, person, admin }) => {
  test.setTimeout(600_000)
  // A ligada passa mais que o CP_IDLE_TIMEOUT sem terminal, enquanto os serviços reiniciam.
  const { limits } = await admin.send<{ limits: object }>("GET", "/api/v1/limits")
  await admin.send("PUT", "/api/v1/limits", { ...limits, idleSuspend: 0 })
  await person.api.send("POST", "/api/v1/connections", {
    provider: "gitlab",
    token: "token-ana",
    repositories: { all: true, only: [] },
  })
  const on = await person.createSandbox({ title: "Ligada", repoUrl: REPO_URL })
  const off = await person.createSandbox({ title: "Guardada" })
  await person.api.send("POST", `/api/v1/sandboxes/${off.id}/suspend`)
  await expect.poll(async () => (await person.api.sandbox(off.id)).state, { timeout: 60_000 }).toBe("suspended")
  const containers = [await containerOf(on.id), await containerOf(off.id)]
  const trigger = await person.api.send<Trigger>("POST", "/api/v1/triggers", {
    repoUrl: REPO_URL,
    label: "agent",
    blueprint: "linux-claude",
  })
  const outside = await Api.anonymous()
  // Um evento sem a label: é aceito e não abre tarefa.
  const send = async (token: string) => {
    const data = { object_kind: "issue", project: { path_with_namespace: "acme/api" }, user: { id: 7, username: "ana" }, object_attributes: { iid: 3, author_id: 7, title: "x", action: "open" }, labels: [] }
    return (await outside.http.post(trigger.webhookUrl, { headers: { "X-Gitlab-Token": token }, data })).status()
  }
  expect(await send(trigger.secret)).toBeLessThan(300)
  const connected = () => person.api.sandbox(on.id).then((s) => s.connected)

  const before = await tokenOf(on.id)
  await apply((env) => {
    const old = /^AGENT_KEY=(.+)$/m.exec(env)![1]
    return env.replace(/^AGENT_KEY=.+$/m, `AGENT_KEY=${randomBytes(32).toString("hex")}\nAGENT_KEY_PREVIOUS=${old}`)
  })
  await expect.poll(connected, { timeout: 60_000 }).toBe(true)
  expect(await send(trigger.secret), "o segredo antigo, durante a troca").toBeLessThan(300)
  const { secret } = await person.api.send<Trigger>("GET", `/api/v1/triggers/${trigger.id}/webhook`)
  expect(secret).not.toBe(trigger.secret)
  expect(await send(secret), "o segredo novo, durante a troca").toBeLessThan(300)

  // Renovada, a ligada já tem um token da chave nova.
  await expect.poll(() => tokenOf(on.id), { timeout: 90_000, intervals: [2000] }).not.toBe(before)
  await apply((env) => env.replace(/^AGENT_KEY_PREVIOUS=.+\n/m, ""))
  await expect.poll(connected, { timeout: 60_000 }).toBe(true)
  expect(await send(trigger.secret), "o segredo antigo, depois da troca").toBe(401)
  expect(await send(secret)).toBeLessThan(300)

  // Outra troca, sem a anterior: o segredo antigo não pode continuar valendo.
  await apply((env) => env.replace(/^AGENT_KEY=.+$/m, `AGENT_KEY=${randomBytes(32).toString("hex")}`))
  expect(await send(secret), "o segredo de uma chave trocada sem a anterior").toBe(401)
  const latest = await person.api.send<Trigger>("GET", `/api/v1/triggers/${trigger.id}/webhook`)
  expect(await send(latest.secret), "o segredo da chave de agora").toBeLessThan(300)
  await expect.poll(connected, { timeout: 60_000 }).toBe(true)
  await outside.close()

  await person.api.send("POST", `/api/v1/sandboxes/${off.id}/resume`)
  await app.reload()
  await expectConnected(app, "Guardada")
  await expectConnected(app, "Ligada")
  expect([await containerOf(on.id), await containerOf(off.id)]).toEqual(containers)
  const terminal = await openSession(app, "Ligada", "depois")
  await terminal.type("buscar")
  await terminal.expectText("busca concluída")
})

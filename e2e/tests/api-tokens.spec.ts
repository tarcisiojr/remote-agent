import { execFile } from "node:child_process"
import { readFileSync } from "node:fs"
import { join } from "node:path"
import { promisify } from "node:util"

import { Api } from "../support/api.ts"
import { logsOf } from "../support/docker.ts"
import { platform } from "../support/platform.ts"
import { receivedByScm } from "../support/scm.ts"
import { expect, test } from "../support/test.ts"

/** Os comandos da documentação, na ordem em que aparecem. */
function documentedScript(): string {
  const doc = readFileSync(join(import.meta.dirname, "../../docs/development/api-tokens.md"), "utf8")
  return [...doc.matchAll(/^```bash\n(.*?)^```$/gms)].map((m) => m[1]).join("\n")
}

test("o script da documentação cria a sandbox, abre o MR e apaga tudo com um token", async ({ app, admin, person }) => {
  await admin.send("PUT", "/api/v1/token-policy", { enabled: true, maxDays: 30 })
  await person.api.send("POST", "/api/v1/connections", { provider: "gitlab", token: "token-ana" })

  await app.getByRole("button", { name: "Configurações" }).click()
  await app.getByRole("button", { name: "Tokens de API" }).click()
  await app.getByRole("button", { name: "Novo token" }).click()
  await app.getByLabel("Nome").fill("CI")
  await app.getByRole("combobox", { name: "Sandboxes" }).click()
  await app.getByRole("option", { name: "Ver e alterar" }).click()
  await app.getByRole("button", { name: "Criar token" }).click()
  const token = await app.getByRole("alert").filter({ hasText: "Token CI criado" }).locator("code").innerText()
  expect(token).toMatch(/^rat_/)
  await app.getByRole("button", { name: "Já copiei" }).click()

  const { stdout } = await promisify(execFile)("bash", ["-euo", "pipefail", "-c", documentedScript()], {
    env: { ...process.env, RA_URL: platform.url, RA_TOKEN: token },
    timeout: 90_000,
  })
  expect(stdout).toContain("https://git.example.com/acme/api/-/merge_requests/1")
  const id = /sandbox: (sbx-\S+)/.exec(stdout)?.[1]
  expect(id).toBeTruthy()
  expect((await receivedByScm()).map((r) => r.body.source_branch)).toContain("corrigir-login")
  await expect
    .poll(async () => (await person.api.fetch("GET", `/api/v1/sandboxes/${id}`)).status(), { timeout: 60_000 })
    .toBe(404)

  // A auditoria diz qual token agiu, e o valor não sai em lugar nenhum.
  const { results } = await admin.send<{ results: { action: string; tokenName?: string }[] }>(
    "GET",
    `/api/v1/audit?target=${id}`
  )
  const acted = results.filter((e) => e.tokenName === "CI").map((e) => e.action)
  expect(acted).toEqual(expect.arrayContaining(["sandbox.create", "session.create", "merge_request.create"]))
  expect(await logsOf(`${platform.run}-controlplane-1`)).not.toContain(token)

  // O token não passa do escopo nem entra no que é do navegador.
  const outside = await Api.anonymous()
  const call = async (path: string) =>
    (await outside.http.get(path, { headers: { Authorization: `Bearer ${token}` } })).status()
  expect(await call("/api/v1/openapi.json")).toBe(200)
  expect(await call("/api/v1/tasks")).toBe(403)
  expect(await call("/api/v1/secrets")).toBe(403)

  await app.getByRole("button", { name: "Revogar CI" }).click()
  await app.getByRole("alertdialog").getByRole("button", { name: "Revogar" }).click()
  await expect(app.getByText("Nenhum token.")).toBeVisible()
  expect(await call("/api/v1/sandboxes")).toBe(401)
  await outside.close()
})

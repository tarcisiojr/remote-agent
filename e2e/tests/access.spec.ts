import { expect, test } from "../support/test.ts"

const ADMIN_SECTIONS = ["Acesso", "Times", "Agentes homologados", "Tempos e limites", "Rede", "Tema", "Auditoria"]

test("quem é dev não vê telas nem alcança rotas de administrador", async ({ app, person }) => {
  await app.getByRole("button", { name: "Configurações" }).click()
  const sections = app.getByRole("navigation", { name: "Seções das configurações" })
  await expect(sections.getByRole("button", { name: "Blueprints" })).toBeVisible()
  for (const name of ADMIN_SECTIONS) {
    await expect(sections.getByRole("button", { name, exact: true })).toHaveCount(0)
  }

  const calls: [string, string, unknown?][] = [
    ["GET", "/api/v1/access"],
    ["GET", "/api/v1/access/people"],
    ["POST", "/api/v1/access/people", { name: "X", email: "x@example.com", role: "admin" }],
    ["PUT", "/api/v1/agents", { enabled: ["claude"], default: "claude" }],
    ["DELETE", "/api/v1/agents/custom/eco"],
    ["GET", "/api/v1/limits"],
    ["PUT", "/api/v1/limits", {}],
    ["POST", "/api/v1/limits/preview", {}],
    ["GET", "/api/v1/network/hosts"],
    ["POST", "/api/v1/network/hosts", { host: "proibido.example.com" }],
    ["GET", "/api/v1/themes"],
    ["GET", "/api/v1/audit"],
    ["PUT", "/api/v1/organization", { name: "X", policy: { maintainersEdit: true } }],
    ["POST", "/api/v1/teams", { name: "X" }],
  ]
  for (const [method, path, body] of calls) {
    expect((await person.api.fetch(method, path, body)).status(), `${method} ${path}`).toBe(403)
  }
})

test("quem administra vê as telas da empresa", async ({ page, newPerson }) => {
  const boss = await newPerson("Bia", "admin")
  await page.context().addCookies((await boss.api.http.storageState()).cookies)
  await page.goto("/")
  await page.getByRole("button", { name: "Configurações" }).click()
  const sections = page.getByRole("navigation", { name: "Seções das configurações" })
  for (const name of ADMIN_SECTIONS) {
    await expect(sections.getByRole("button", { name, exact: true })).toBeVisible()
  }
})

test("uma pessoa não alcança a sandbox de outra pela API", async ({ person, newPerson }) => {
  const other = await newPerson("Caio")
  const { id } = await person.createSandbox({ title: "Só da Ana" })
  await person.api.send("POST", `/api/v1/sandboxes/${id}/sessions`, { name: "privada" })

  const list = await other.api.send<{ results: unknown[] }>("GET", "/api/v1/sandboxes")
  expect(list.results).toEqual([])
  const base = `/api/v1/sandboxes/${id}`
  // As que destroem algo ficam no fim: a dona também as chama, nesta ordem.
  const calls: [string, string, unknown?][] = [
    ["GET", base],
    ["PATCH", base, { title: "minha" }],
    ["GET", `${base}/changes`],
    ["GET", `${base}/sessions/privada/terminal`],
    ["POST", `${base}/sessions`, { name: "invasora" }],
    ["POST", `${base}/uploads?name=x.txt`, "x"],
    ["POST", `${base}/previews`, { port: 8080 }],
    ["POST", `${base}/blueprints`, { name: "Cópia", description: "" }],
    ["DELETE", `${base}/sessions/privada`],
    ["POST", `${base}/suspend`],
    ["POST", `${base}/resume`],
    ["DELETE", base],
  ]
  // 404, e não 403: nem a existência da sandbox é contada.
  for (const [method, path, body] of calls) {
    expect((await other.api.fetch(method, path, body)).status(), `${method} ${path}`).toBe(404)
  }

  const kept = await person.api.sandbox(id)
  expect(kept).toMatchObject({ title: "Só da Ana", state: "running" })
  expect(kept.sessions.map((s) => s.name)).toEqual(["privada"])

  // Rota que não existe também responde 404: para a dona, nenhuma pode responder.
  for (const [method, path, body] of calls) {
    expect((await person.api.fetch(method, path, body)).status(), `a dona em ${method} ${path}`).not.toBe(404)
  }
})

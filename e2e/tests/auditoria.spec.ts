import { randomUUID } from "node:crypto"
import { readFile } from "node:fs/promises"

import { receivedByHook } from "../support/scm.ts"
import { expect, test } from "../support/test.ts"

interface Line {
  id: string
  type: string
  data: { entry: { action: string; target: string; detail?: string } }
}

test("a auditoria chega ao destino e ao arquivo com o mesmo id, sem o nome das sessões", async ({ page, admin, person }) => {
  const mark = randomUUID()
  await admin.send("PUT", "/api/v1/webhook-policy", { enabled: true, hosts: [] })
  const hook = await admin.send<{ id: string }>("POST", "/api/v1/webhooks", {
    name: `siem-${mark}`,
    url: `https://git.example.com/hooks/instavel-${mark}`,
    scope: "organization",
    events: ["audit.recorded"],
  })
  try {
    const { id } = await person.createSandbox({ title: `Auditada ${mark}` })
    const session = `sessao-${mark}`
    await person.api.send("POST", `/api/v1/sandboxes/${id}/sessions`, { name: session })

    // O destino recusa o primeiro pedido; a nova tentativa leva o mesmo id.
    const mine = async () =>
      (await receivedByHook(`instavel-${mark}`)).map((r) => ({ hook: r.headers["webhook-id"], line: JSON.parse(r.body) as Line }))
        .filter((r) => r.line.data.entry.target === id)
    await expect
      .poll(async () => (await mine()).map((r) => r.line.data.entry.action), { timeout: 60_000 })
      .toEqual(expect.arrayContaining(["sandbox.create", "session.create"]))
    const got = await mine()
    for (const r of got) expect(r.hook).toBe(r.line.id)
    expect(JSON.stringify(got)).not.toContain(session)

    const file = await admin.fetch("GET", `/api/v1/audit/export?format=jsonl&target=${id}`)
    expect(file.status()).toBe(200)
    const text = await file.text()
    expect(text).not.toContain(session)
    const lines = text.trim().split("\n").map((l) => JSON.parse(l) as Line)
    for (const r of got) expect(lines).toContainEqual(r.line)

    // Pausar a cópia não passa calado: o registro da pausa ainda chega, e o do que faltou, na volta.
    const about = async () =>
      (await receivedByHook(`instavel-${mark}`)).map((r) => (JSON.parse(r.body) as Line).data.entry)
        .filter((e) => e.target === hook.id).map((e) => e.action)
    await admin.send("PATCH", `/api/v1/webhooks/${hook.id}`, { state: "paused" })
    await expect.poll(about, { timeout: 60_000 }).toContain("webhook.update")
    await page.context().addCookies((await admin.http.storageState()).cookies)
    await page.goto("/")
    await page.getByRole("button", { name: "Configurações" }).click()
    await page.getByRole("navigation", { name: "Seções das configurações" }).getByRole("button", { name: "Webhooks", exact: true }).click()
    await expect(page.getByRole("button", { name: `siem-${mark}` })).toContainText("sem a auditoria desde")
    await admin.send("PATCH", `/api/v1/webhooks/${hook.id}`, { state: "active" })
    await expect.poll(about, { timeout: 60_000 }).toContain("webhook.resume")

    // Quem não administra nem audita não exporta, nem cria um webhook com a auditoria.
    expect((await person.api.fetch("GET", "/api/v1/audit/export?format=csv")).status()).toBe(403)
    const own = { name: "x", url: "https://git.example.com/hooks/x", scope: "personal", events: ["audit.recorded"] }
    expect((await person.api.fetch("POST", "/api/v1/webhooks", own)).status()).toBe(422)
  } finally {
    await admin.send("DELETE", `/api/v1/webhooks/${hook.id}`)
  }
})

test("quem administra baixa a auditoria e muda os prazos vendo o que sairia", async ({ page, admin }) => {
  await page.context().addCookies((await admin.http.storageState()).cookies)
  await page.goto("/")
  await page.getByRole("button", { name: "Configurações" }).click()
  const nav = page.getByRole("navigation", { name: "Seções das configurações" })
  await nav.getByRole("button", { name: "Auditoria", exact: true }).click()
  await page.getByRole("button", { name: "Exportar", exact: true }).click()
  const [file] = await Promise.all([
    page.waitForEvent("download"),
    page.getByRole("button", { name: "Baixar arquivo" }).click(),
  ])
  const csv = await readFile(await file.path(), "utf8")
  expect(csv).toMatch(/^"version","id","timestamp","entry_id","action",/)
  await expect(page.getByText("exportou a auditoria").first()).toBeVisible()

  const { retention } = await admin.send<{ retention: object }>("GET", "/api/v1/retention")
  try {
    await nav.getByRole("button", { name: "Retenção de dados", exact: true }).click()
    const field = page.getByRole("combobox", { name: "Tarefas e revisões encerradas" })
    await field.click()
    await page.getByRole("option", { name: "2 anos" }).click()
    await expect(page.getByText("Salvar não apaga nada agora.")).toBeVisible()
    await page.getByRole("button", { name: "Salvar", exact: true }).click()
    await page.getByRole("alertdialog").getByRole("button", { name: "Salvar", exact: true }).click()
    await expect(page.getByText("Prazos salvos")).toBeVisible()
    await page.reload()
    expect(await admin.send("GET", "/api/v1/retention")).toMatchObject({ retention: { taskDays: 730 } })
    // Abaixo do mínimo da instalação, nem pela API.
    const now = await admin.send<{ retention: object }>("GET", "/api/v1/retention")
    const short = await admin.fetch("PUT", "/api/v1/retention", { ...now.retention, auditDays: 1, confirm: true })
    expect(short.status()).toBe(422)
  } finally {
    const now = await admin.send<{ retention: { revision: number } }>("GET", "/api/v1/retention")
    await admin.send("PUT", "/api/v1/retention", { ...retention, revision: now.retention.revision, confirm: true })
  }
})

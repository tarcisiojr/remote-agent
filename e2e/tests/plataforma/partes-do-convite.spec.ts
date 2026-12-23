import { readFile } from "node:fs/promises"

import { REPO_URL } from "../../support/platform.ts"
import { makeTeam, setSharing, shareWith } from "../../support/sharing.ts"
import { expect, test } from "../../support/test.ts"
import { expectConnected, openSession, signIn } from "../../support/ui.ts"

// Um de cada vez: mudam as regras da organização, e o fim as devolve ao padrão.
test.describe.configure({ mode: "default" })
test.afterEach(({ admin }) => setSharing(admin, {}))

test("a dona mostra as mudanças e os anexos a uma colega, e tira na hora", async ({ admin, page, browser, newPerson }) => {
  const [ana, duda] = [await newPerson("Ana"), await newPerson("Duda")]
  await makeTeam(admin, [ana, duda])
  await ana.api.send("POST", "/api/v1/connections", {
    provider: "gitlab",
    token: "token-ana",
    repositories: { all: true, only: [] },
  })
  await setSharing(admin, { attachments: true })
  const { id } = await ana.createSandbox({ title: "Por partes", repoUrl: REPO_URL })
  await signIn(page, ana)
  await expectConnected(page, "Por partes")
  const terminal = await openSession(page, "Por partes", "partes")
  await terminal.type("publicar agent/por-partes")
  await terminal.expectText("publicado")
  const { guest, shareId } = await shareWith(browser, ana, duda, id, "partes", "watch")
  const seen = `/api/v1/shared-sessions/${shareId}`
  const status = async (path: string) => (await duda.api.fetch("GET", `${seen}/${path}`)).status()

  await test.step("o convite nasce sem as duas", async () => {
    await expect(guest.getByRole("button", { name: "Mudanças", exact: true })).toHaveCount(0)
    expect([await status("changes"), await status("attachments")]).toEqual([403, 403])
  })

  await page.reload() // o convite foi feito por fora desta tela
  await terminal.expectText("publicado")
  await page.locator('input[type="file"]').setInputFiles({
    name: "nota.html",
    mimeType: "text/html",
    buffer: Buffer.from("<script>document.title = 'invadida'</script>"),
  })
  await expect(page.getByText("nota.html anexado")).toBeVisible()
  await page.getByRole("button", { name: /^Compartilhar/ }).click()
  await page.getByRole("button", { name: "Mudanças e anexos para Duda: não vê" }).click()

  await test.step("ligadas, a colega lê o diff e baixa o anexo, que não abre no navegador", async () => {
    await expect(page.getByText(/da sandbox inteira, também os das outras sessões/)).toBeVisible()
    await expect(page.getByText(/Confira se há senhas ou chaves/)).toBeVisible()
    await page.getByRole("switch", { name: "Mudanças para Duda" }).click()
    await expect(page.getByRole("button", { name: "Mudanças e anexos para Duda: só mudanças" })).toBeVisible()
    await page.getByRole("switch", { name: "Anexos para Duda" }).click()
    await expect(page.getByRole("button", { name: "Mudanças e anexos para Duda: vê os dois" })).toBeVisible()

    await guest.getByRole("button", { name: "Mudanças", exact: true }).click()
    const changes = guest.getByRole("dialog", { name: "Mudanças" })
    await expect(changes.getByText(/Branch agent\/por-partes/)).toBeVisible()
    await changes.getByRole("tabpanel").getByRole("button").first().click()
    await expect(guest.getByRole("button", { name: "Voltar aos arquivos" })).toBeVisible()
    await expect(guest.getByRole("dialog").getByRole("table")).toBeVisible()
    await guest.keyboard.press("Escape")

    await guest.getByRole("button", { name: "Anexos", exact: true }).click()
    const [download] = await Promise.all([
      guest.waitForEvent("download"),
      guest.getByRole("button", { name: "Baixar nota.html" }).click(),
    ])
    expect(download.suggestedFilename()).toBe("nota.html")
    expect(await readFile(await download.path(), "utf8")).toContain("invadida")
    expect(await guest.title()).not.toContain("invadida")
    const { attachments } = await duda.api.send<{ attachments: { id: string }[] }>("GET", `${seen}/attachments`)
    const file = await duda.api.fetch("GET", `${seen}/attachments/${attachments[0].id}`)
    expect(file.status()).toBe(200)
    const headers = file.headers()
    expect(headers["content-type"]).toBe("application/octet-stream")
    expect(headers["content-disposition"]).toContain("attachment")
    expect(headers["content-security-policy"]).toContain("sandbox")
  })

  await test.step("nada além disso se abre, nem para outra pessoa", async () => {
    for (const path of ["changes", "sessions/partes/terminal", "sessions/partes/shares"]) {
      expect((await duda.api.fetch("GET", `/api/v1/sandboxes/${id}/${path}`)).status(), path).toBe(404)
    }
    for (const path of ["changes", "attachments", "attachments/nota.html"]) {
      expect((await admin.fetch("GET", `${seen}/${path}`)).status(), path).toBe(404)
    }
  })

  await test.step("tirar os anexos fecha o painel dela, e a tela continua", async () => {
    await page.getByRole("switch", { name: "Anexos para Duda" }).click()
    await expect(guest.getByText("Ana não mostra mais os anexos")).toBeVisible({ timeout: 10_000 })
    await expect(guest.getByRole("dialog")).toHaveCount(0)
    await expect(guest.getByText(/Você está acompanhando a sessão de Ana/)).toBeVisible()
    expect([await status("changes"), await status("attachments/nota.html")]).toEqual([200, 403])
  })

  await test.step("a auditoria diz quem baixou, e não o conteúdo", async () => {
    const { results } = await admin.send<{ results: { action: string; actorId: string; target: string }[] }>("GET", "/api/v1/audit?_limit=200")
    const mine = results.filter((e) => e.target === id).map((e) => e.action)
    expect(mine).toContain("session.attachment_download")
    expect(mine.filter((a) => a === "session.access_on")).toHaveLength(2)
    expect(mine).toContain("session.access_off")
    expect(JSON.stringify(results)).not.toContain("invadida")
  })
  await guest.context().close()
})

test("desligar a regra apaga a permissão, e ligar de novo não a devolve", async ({ admin, newPerson }) => {
  const [ana, duda] = [await newPerson("Ana"), await newPerson("Duda")]
  const team = await makeTeam(admin, [ana, duda])
  const { id } = await ana.createSandbox({ title: "Regra das partes" })
  const session = `/api/v1/sandboxes/${id}/sessions`
  await ana.api.send("POST", session, { name: "s1" })
  await expect.poll(async () => (await ana.api.sandbox(id)).sessions.map((s) => s.name)).toContain("s1")
  const { shares } = await ana.api.send<{ shares: { id: string }[] }>("POST", `${session}/s1/shares`, { teamId: team.id, seconds: 600 })
  const show = async (changes: boolean, attachments: boolean) =>
    (await ana.api.fetch("PUT", `${session}/s1/shares/access`, { teamId: team.id, changes, attachments })).status()
  const files = async () => (await duda.api.fetch("GET", `/api/v1/shared-sessions/${shares[0].id}/attachments`)).status()

  expect(await show(false, true), "de fábrica, a organização não oferece os anexos").toBe(403)
  await setSharing(admin, { attachments: true })
  expect(await show(false, true)).toBe(204)
  expect(await files()).toBe(200)
  await setSharing(admin, {})
  expect(await files()).toBe(403)
  await setSharing(admin, { attachments: true })
  expect(await files(), "é preciso a dona ligar de novo").toBe(403)
})

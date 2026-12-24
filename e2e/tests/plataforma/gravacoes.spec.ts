import { randomBytes } from "node:crypto"
import { readFile } from "node:fs/promises"
import type { Page } from "@playwright/test"

import type { Api } from "../../support/api.ts"
import { makeTeam, shareWith } from "../../support/sharing.ts"
import { expect, test } from "../../support/test.ts"
import { expectConnected, openSection, openSession, signIn, TerminalPage } from "../../support/ui.ts"

/** Troca a regra de gravar da organização; vazia, volta à de fábrica, que não grava. */
async function setRecording(admin: Api, recording: object) {
  const { name, policy } = await admin.send<{ name: string; policy: object }>("GET", "/api/v1/organization")
  await admin.send("PUT", "/api/v1/organization", { name, policy: { ...policy, recording } })
}

const strip = (page: Page) => page.getByText(/^Gravando esta sessão/)

async function record(page: Page) {
  await page.getByRole("button", { name: "Gravar", exact: true }).click()
  const panel = page.getByRole("dialog", { name: "Gravar a sessão" })
  await expect(panel.getByText(/Só você pode ver/)).toBeVisible()
  await panel.getByRole("button", { name: "Começar a gravar" }).click()
  await expect(strip(page)).toBeVisible()
}

// Um de cada vez: mudam a regra da organização, e o fim a devolve.
test.describe.configure({ mode: "default" })
test.afterEach(({ admin }) => setRecording(admin, {}))

test("a dona grava com aviso a quem acompanha, e só ela revê, sem o segredo", async ({
  admin,
  page,
  browser,
  newPerson,
}) => {
  test.setTimeout(240_000)
  const [ana, duda, gil] = [await newPerson("Ana"), await newPerson("Duda"), await newPerson("Gil", "admin")]
  await makeTeam(admin, [ana, duda])
  const id = randomBytes(4).toString("hex")
  const [title, session, secret] = [`Gravada ${id}`, `filme-${id}`, `segredo-${id}-longo`]
  await ana.api.send("PUT", `/api/v1/secrets/CHAVE_${id.toUpperCase()}`, { value: secret })
  const sandbox = await ana.createSandbox({ title })
  await signIn(page, ana)
  await expectConnected(page, title)
  const terminal = await openSession(page, title, session)
  await terminal.type("antes de gravar")
  await terminal.expectText("eco: antes de gravar")
  const base = `/api/v1/sandboxes/${sandbox.id}/sessions/${session}/recording`

  await test.step("de fábrica, não há como gravar", async () => {
    await expect(page.getByRole("button", { name: "Gravar", exact: true })).toHaveCount(0)
    expect((await ana.api.fetch("POST", base)).status()).toBe(403)
  })

  await setRecording(admin, { enabled: true })
  await page.reload()
  await terminal.expectText("eco: antes de gravar")
  const { guest } = await shareWith(browser, ana, duda, sandbox.id, session, "watch")
  const screen = new TerminalPage(guest)
  await screen.expectText("eco: antes de gravar")
  const notice = guest.getByText("Ana está gravando esta sessão")
  await expect(notice).toHaveCount(0)

  await test.step("ligar no meio avisa quem já acompanha", async () => {
    await record(page)
    await expect(notice).toBeVisible({ timeout: 10_000 })
    await terminal.type("durante a gravação")
    await terminal.expectText("eco: durante a gravação")
    await terminal.type(secret)
    await terminal.expectText(`eco: ${secret}`)
  })

  await test.step("parar tira o aviso, e o que vem depois não entra", async () => {
    await page.getByRole("button", { name: "Parar de gravar" }).click()
    await expect(strip(page)).toHaveCount(0)
    await expect(notice).toHaveCount(0)
    await terminal.type("depois de parar")
    await terminal.expectText("eco: depois de parar")
  })

  const [recording] = (await ana.api.send<{ results: { id: string }[] }>("GET", "/api/v1/recordings")).results
  const content = `/api/v1/recordings/${recording.id}/content`

  await test.step("a sandbox some, e a gravação fica", async () => {
    await ana.api.send("DELETE", `/api/v1/sandboxes/${sandbox.id}`)
    await openSection(page, "Gravações")
    await page.getByRole("button", { name: `Ver a gravação ${title}, ${session}`, exact: false }).click()
    await page.getByRole("button", { name: "Tocar", exact: true }).click()
    await page.getByRole("slider", { name: "Posição na gravação" }).focus()
    await page.keyboard.press("End")
    const player = new TerminalPage(page)
    await player.expectText("eco: durante a gravação")
    const text = await player.text()
    expect(text).toContain("antes de gravar") // a tela como estava ao começar
    expect(text).not.toContain(secret)
    expect(text).not.toContain("depois de parar")
  })

  await test.step("baixa um asciicast, também sem o segredo", async () => {
    const [download] = await Promise.all([
      page.waitForEvent("download"),
      page.getByRole("link", { name: /^Baixar a gravação/ }).click(),
    ])
    const file = await readFile(await download.path(), "utf8")
    expect(JSON.parse(file.split("\n")[0])).toMatchObject({ version: 2 })
    expect(file).toContain("durante a grava")
    expect(file).not.toContain(secret)
  })

  await test.step("ninguém mais a abre, e quem administra só vê que ela existe", async () => {
    for (const other of [duda, gil]) {
      for (const [method, path] of [
        ["GET", content],
        ["GET", content.replace("content", "download")],
        ["DELETE", `/api/v1/recordings/${recording.id}`],
      ] as const) {
        expect((await other.api.fetch(method, path)).status(), `${other.name} em ${method} ${path}`).toBe(404)
      }
      expect((await other.api.send<{ results: unknown[] }>("GET", "/api/v1/recordings")).results).toEqual([])
    }
    expect((await duda.api.fetch("GET", "/api/v1/organization/recordings")).status()).toBe(403)
    const all = JSON.stringify(await gil.api.send("GET", "/api/v1/organization/recordings?_limit=200"))
    expect(all).toContain(ana.email)
    expect(all).not.toContain(title)
    expect(all).not.toContain(session)
  })

  await test.step("apagada, não abre mais", async () => {
    await page.getByRole("button", { name: /^Apagar a gravação/ }).click()
    await page.getByRole("button", { name: "Apagar", exact: true }).click()
    await expect(page.getByText("Nenhuma gravação")).toBeVisible()
    expect((await ana.api.fetch("GET", content)).status()).toBe(404)
  })
  await guest.context().close()
})

test("quando a organização deixa de permitir, a gravação em andamento para", async ({ admin, page, newPerson }) => {
  const ana = await newPerson("Ana")
  const title = `Cortada ${randomBytes(4).toString("hex")}`
  await setRecording(admin, { enabled: true })
  await ana.createSandbox({ title })
  await signIn(page, ana)
  await expectConnected(page, title)
  await openSession(page, title, "corte")
  await record(page)
  await setRecording(admin, { enabled: false })
  await expect(page.getByText(/A regra da organização ou do time mudou/)).toBeVisible()
  await expect(strip(page)).toHaveCount(0)
  await expect(page.getByRole("button", { name: "Gravar", exact: true })).toHaveCount(0)
})

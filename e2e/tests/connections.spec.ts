import { randomBytes } from "node:crypto"
import type { Page } from "@playwright/test"

import { logsOf } from "../support/docker.ts"
import { platform, REPO_URL } from "../support/platform.ts"
import { readsFromScm } from "../support/scm.ts"
import { expect, test } from "../support/test.ts"
import { expectConnected, openSession, sandboxAction } from "../support/ui.ts"

const PERSONAL_REPO = "https://git.example.com/ana/site.git"

async function openAccounts(page: Page) {
  await page.getByRole("button", { name: "Configurações" }).click()
  await page.getByRole("button", { name: "Contas de código" }).click()
}

test("cada repositório usa a conta certa, e apagar uma não passa para a outra", async ({ app, person, admin }) => {
  // Contas só deste teste: o servidor simulado recebe também as dos outros.
  const id = randomBytes(4).toString("hex")
  const [work, personal] = [`ana-${id}`, `pessoal-${id}`]
  const accountsOf = async (repo: string) =>
    new Set((await readsFromScm()).filter((r) => r.repo === repo && r.account.endsWith(id)).map((r) => r.account))

  await test.step("conecta duas contas no mesmo servidor", async () => {
    await openAccounts(app)
    const form = app.getByRole("form", { name: "Conectar conta" })
    await form.getByLabel("Token de acesso pessoal").fill(`token-${work}`)
    await form.getByRole("button", { name: "Conectar" }).click()
    await app.getByRole("button", { name: "Conectar outra conta" }).click()
    await form.getByLabel("Token de acesso pessoal").fill(`token-${personal}`)
    await form.getByLabel("Nome").fill("Pessoal")
    await form.getByLabel("Preferida em (opcional)").fill("ana")
    await form.getByRole("button", { name: "Conectar" }).click()
    await expect(app.getByRole("heading", { name: "Pessoal" })).toBeVisible()
    await expect(app.getByRole("heading", { name: `${work} em git.example.com` })).toBeVisible()
  })

  await test.step("a conta aparece sozinha pelo repositório", async () => {
    for (const [title, repo, account] of [
      ["API da acme", REPO_URL, `${work} em git.example.com`],
      ["Site pessoal", PERSONAL_REPO, "Pessoal"],
    ]) {
      await app.getByRole("button", { name: "Nova sandbox" }).click()
      await app.getByLabel("Do que se trata").fill(title)
      await app.getByLabel("Repositório", { exact: true }).fill(repo)
      await expect(app.getByRole("combobox", { name: "Conta de código" })).toContainText(account)
      const creating = app.waitForResponse((r) => r.request().method() === "POST" && r.url().endsWith("/api/v1/sandboxes"))
      await app.getByRole("button", { name: "Criar sandbox" }).click()
      const created = await creating
      expect(created.status(), created.ok() ? "" : await created.text()).toBe(202)
      await expect(app.getByRole("button", { name: "Criar sandbox" })).toHaveCount(0)
    }
    await expectConnected(app, "API da acme")
    await expectConnected(app, "Site pessoal")
    await expect.poll(() => accountsOf("acme/api")).toEqual(new Set([work]))
    await expect.poll(() => accountsOf("ana/site")).toEqual(new Set([personal]))
  })

  const terminal = await openSession(app, "Site pessoal", "site")
  await test.step("o token não está na sandbox", async () => {
    // A procura funciona: o endereço do repositório está lá.
    await terminal.type("procurar git.example.com")
    await terminal.expectText("procura: achou")
    await terminal.type(`procurar token-${personal}`)
    await terminal.expectText("procura: nada")
    await terminal.type("buscar")
    await terminal.expectText("busca concluída")
  })

  await test.step("apagar a conta mostra quem a usa e não troca a identidade", async () => {
    await openAccounts(app)
    await app.getByRole("button", { name: "Mais ações de Pessoal" }).click()
    await app.getByRole("menuitem", { name: "Apagar" }).click()
    const dialog = app.getByRole("alertdialog")
    await expect(dialog.getByRole("button", { name: "Site pessoal" })).toBeVisible()
    await expect(dialog.getByRole("button", { name: "API da acme" })).toHaveCount(0)
    await dialog.getByRole("button", { name: "Apagar conta" }).click()
    await expect(app.getByRole("heading", { name: "Pessoal" })).toHaveCount(0)

    await app.getByRole("button", { name: /^ociosa site/ }).click()
    await terminal.type("buscar")
    await terminal.expectText("conecte ou escolha outra conta")
    expect(await accountsOf("ana/site")).toEqual(new Set([personal]))
  })

  await test.step("a pessoa escolhe a outra, e o git volta com ela", async () => {
    await sandboxAction(app, "Site pessoal", "Trocar conta de código")
    await app.getByRole("combobox", { name: "Conta de código" }).click()
    await app.getByRole("option", { name: work }).click()
    await app.getByRole("button", { name: "Salvar" }).click()
    await expect(app.getByRole("dialog")).toHaveCount(0)
    await terminal.type("buscar")
    await expect.poll(() => accountsOf("ana/site")).toEqual(new Set([personal, work]))
  })

  await test.step("nenhum token aparece na API, na auditoria ou nos registros", async () => {
    const seen = await Promise.all([
      person.api.fetch("GET", "/api/v1/connections").then((r) => r.text()),
      person.api.fetch("GET", "/api/v1/sandboxes").then((r) => r.text()),
      admin.fetch("GET", "/api/v1/audit?_limit=200").then((r) => r.text()),
      ...["controlplane", "relay", "egress"].map((s) => logsOf(`${platform.run}-${s}-1`)),
    ])
    expect(seen[0]).toContain(work)
    expect(seen[2]).toContain("connection.delete")
    expect(seen[3]).not.toBe("")
    for (const text of seen) {
      expect(text).not.toContain(`token-${work}`)
      expect(text).not.toContain(`token-${personal}`)
    }
  })
})

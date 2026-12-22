import { randomBytes } from "node:crypto"
import type { Page } from "@playwright/test"

import { readsFromScm } from "../support/scm.ts"
import { expect, test } from "../support/test.ts"
import { expectConnected, openSession } from "../support/ui.ts"

const PERSONAL_REPO = "https://git.example.com/ana/site.git"
const REFUSED = "a conta de código não está liberada para git.example.com/"

async function openAccounts(page: Page) {
  await page.getByRole("button", { name: "Configurações" }).click()
  await page.getByRole("button", { name: "Contas de código" }).click()
}

test("a conta só trabalha nos repositórios escolhidos, e retirar um vale na hora", async ({ app, person }) => {
  const account = `ana-${randomBytes(4).toString("hex")}`
  const list = app.getByRole("form", { name: "Repositórios liberados" })
  const entry = list.getByLabel("Adicionar repositório ou grupo")
  const save = async () => {
    await list.getByRole("button", { name: "Salvar repositórios" }).click()
    await expect(list).toHaveCount(0)
  }

  await test.step("conecta a conta e escolhe o repositório pela busca", async () => {
    await openAccounts(app)
    const form = app.getByRole("form", { name: "Conectar conta" })
    await form.getByLabel("Token de acesso pessoal").fill(`token-${account}`)
    await form.getByLabel("Repositórios em que os agentes trabalham").click()
    await app.getByRole("option", { name: "Só os que eu escolher" }).click()
    await form.getByRole("button", { name: "Conectar" }).click()
    await entry.fill("api")
    await app.getByRole("option", { name: "acme/api" }).click()
    await expect(list.getByRole("list", { name: "Repositórios da lista" })).toContainText("git.example.com/acme/api")
    await save()
    await expect(app.getByText("Só em 1 repositório ou grupo")).toBeVisible()
  })

  await test.step("outro repositório é recusado, na tela e na API", async () => {
    await app.getByRole("button", { name: "Nova sandbox" }).click()
    await app.getByLabel("Do que se trata").fill("API da acme")
    const repo = app.getByLabel("Repositório", { exact: true })
    await repo.fill(PERSONAL_REPO)
    await expect(app.getByText(`${REFUSED}ana/site`)).toBeVisible()
    await expect(app.getByRole("button", { name: "Criar sandbox" })).toBeDisabled()
    const refused = await person.api.fetch("POST", "/api/v1/sandboxes", { blueprint: "linux-claude", repoUrl: PERSONAL_REPO })
    expect(refused.status()).toBe(403)
    expect(await refused.text()).toContain("repository_not_allowed")

    await repo.fill("acme")
    await app.getByRole("option", { name: "acme/api" }).click()
    await expect(repo).toHaveValue("https://git.example.com/acme/api")
    await app.getByRole("button", { name: "Criar sandbox" }).click()
    await expectConnected(app, "API da acme")
  })

  const terminal = await openSession(app, "API da acme", "envio")
  await terminal.type("enviar")
  await terminal.expectText("envio concluído")

  /** Volta à sessão e espera a tela dela: o que se digita antes de o terminal conectar se perde. */
  const reopen = async () => {
    await app.getByRole("button", { name: /^ociosa envio/ }).click()
    await terminal.expectText("envio concluído")
  }

  await test.step("retirado, o push é recusado e a sandbox continua", async () => {
    await openAccounts(app)
    await app.getByRole("button", { name: /^Repositórios de/ }).click()
    await list.getByRole("button", { name: /^Tirar git.example.com\/acme\/api/ }).click()
    await expect(list.getByRole("button", { name: "API da acme" })).toBeVisible()
    await save()

    await reopen()
    await terminal.type("enviar")
    await terminal.expectText(`${REFUSED}acme/api`)
    await terminal.type("ler LEIAME.md")
    await terminal.expectText("conteúdo: repositório da acme")
  })

  await test.step("liberado de novo, volta sem recriar", async () => {
    await openAccounts(app)
    await app.getByRole("button", { name: /^Repositórios de/ }).click()
    await list.getByLabel("Repositórios em que os agentes trabalham").click()
    await app.getByRole("option", { name: "Todos os que o token alcança" }).click()
    await save()
    await reopen()
    await terminal.type("buscar")
    await terminal.expectText("busca concluída")
  })
  expect((await readsFromScm()).filter((r) => r.account === account).map((r) => r.repo)).not.toContain("ana/site")
})

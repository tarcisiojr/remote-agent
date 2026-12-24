import { randomUUID } from "node:crypto"
import type { Page } from "@playwright/test"

import type { Api } from "../../support/api.ts"
import { docker, logsOf } from "../../support/docker.ts"
import { configured, containerOf, loginOf, serveLogin, use, type Entry } from "../../support/mcp.ts"
import { platform } from "../../support/platform.ts"
import { toolCallsTo } from "../../support/scm.ts"
import { expect, test } from "../../support/test.ts"
import { signIn } from "../../support/ui.ts"

interface Policy {
  mcpLogins: boolean
}

/** Muda só a regra do login, com as outras como estão. */
async function setLogins(admin: Api, mcpLogins: boolean) {
  const policy = await admin.send<Policy>("GET", "/api/v1/profile-policy")
  await admin.send("PUT", "/api/v1/profile-policy", { ...policy, mcpLogins })
  return policy.mcpLogins
}

// Muda uma regra da organização, e o fim a devolve ao padrão.
test.afterEach(async ({ admin }) => {
  await setLogins(admin, false)
})

/** Abre o perfil do time e a linha do servidor. */
async function openServer(page: Page, team: string, name: string) {
  await page.getByRole("button", { name: "Configurações" }).click()
  await page.getByRole("button", { name: "Perfis e skills" }).click()
  await page.getByRole("combobox", { name: "Perfil", exact: true }).click()
  await page.getByRole("option", { name: `Time ${team}` }).click()
  await page.getByRole("button", { name: new RegExp(`^${name}`) }).click()
}

test("cada pessoa entra com a própria conta num servidor MCP, e o token não chega à sandbox", async ({ app, admin, person, newPerson, browser }) => {
  test.setTimeout(240_000)
  const name = `conta-${randomUUID().slice(0, 8)}`
  const team = await admin.send<{ id: string; name: string }>("POST", "/api/v1/teams", { name: `Conta ${name}` })
  await admin.send("POST", `/api/v1/teams/${team.id}/members`, { email: person.email, role: "maintainer" })
  const colleague = await newPerson("Bia")
  await admin.send("POST", `/api/v1/teams/${team.id}/members`, { email: colleague.email, role: "member" })

  await test.step("nasce desligado, e a organização liga", async () => {
    expect(await setLogins(admin, true)).toBe(false)
  })

  await test.step("quem cuida do time cadastra e aprova o endereço de login", async () => {
    await app.reload()
    await app.getByRole("button", { name: "Configurações" }).click()
    await app.getByRole("button", { name: "Perfis e skills" }).click()
    await app.getByRole("combobox", { name: "Perfil", exact: true }).click()
    await app.getByRole("option", { name: `Time ${team.name}` }).click()
    await app.getByRole("button", { name: "Novo servidor" }).click()
    await app.getByLabel("Nome", { exact: true }).fill(name)
    await app.getByLabel("Descrição").fill("Busca nos documentos da Acme, com a conta de cada pessoa.")
    await app.getByLabel("Endereço").fill(`https://git.example.com/mcp-login/${name}`)
    await app.getByRole("combobox", { name: "Credencial" }).click()
    await app.getByRole("option", { name: "A conta de cada pessoa (OAuth)" }).click()
    await app.getByRole("button", { name: "Cadastrar servidor" }).click()
    await expect(app.getByText(/Falta aprovar o endereço de login/)).toBeVisible()
    await expect(app.getByRole("button", { name: `Conectar a ${name}` })).toHaveCount(0)
    await app.getByRole("button", { name: "Testar", exact: true }).click()
    await expect(app.getByRole("group", { name: "Endereço de login" })).toContainText(`https://git.example.com/entrar/${name}`)
    await app.getByRole("button", { name: "Aprovar este endereço" }).click()
  })

  const { id } = await person.createSandbox({ title: "Com a minha conta", teamId: team.id })
  let entry: Entry
  await test.step("sem a conta, o agente recebe o servidor e a explicação", async () => {
    await expect.poll(async () => Object.keys(await configured(id))).toContain(name)
    entry = (await configured(id))[name]
    expect((await use(id, entry, "buscar")).text).toContain("ainda não conectou a conta")
    expect(await toolCallsTo(name)).toEqual([])
  })

  await test.step("ela vê o endereço antes de sair, autoriza e volta conectada", async () => {
    await serveLogin(app, name)
    await app.getByRole("button", { name: `Conectar a ${name}` }).click()
    await expect(app.getByRole("alertdialog")).toContainText("git.example.com")
    await expect(app.getByRole("alertdialog")).toContainText("docs:ler")
    await app.getByRole("button", { name: "Ir para a autorização" }).click()
    await app.getByRole("link", { name: "Autorizar", exact: true }).click()
    await expect(app.getByText(`Conectado a ${name}`)).toBeVisible()
    await expect(app).toHaveURL(`${platform.url}/`)
    // Mais de um acesso já passou: o de renovação só vale uma vez, e o token novo não se perdeu.
    await expect(async () => {
      expect((await use(id, entry, "buscar", "prazo-de-entrega")).text).toContain("achei: prazo-de-entrega")
      expect((await loginOf(name)).renewals).toBeGreaterThan(1)
    }).toPass({ timeout: 60_000, intervals: [3_000] })
    expect((await loginOf(name)).clients).toBe(1)
  })

  await test.step("a conta é só dela: a colega do time precisa conectar a própria", async () => {
    const other = await colleague.createSandbox({ title: "Da colega", teamId: team.id })
    const theirs = (await configured(other.id))[name]
    const before = (await toolCallsTo(name)).length
    expect((await use(other.id, theirs, "buscar")).text).toContain("ainda não conectou a conta")
    expect(await toolCallsTo(name)).toHaveLength(before)
    const context = await browser.newContext({ baseURL: platform.url })
    const page = await context.newPage()
    await signIn(page, colleague)
    await openServer(page, team.name, name)
    await expect(page.getByRole("button", { name: `Conectar a ${name}` })).toBeVisible()
    await expect(page.getByRole("button", { name: "Testar", exact: true })).toHaveCount(0)
    await context.close()
  })

  await test.step("nenhum código ou token está na sandbox, nos registros ou na auditoria", async () => {
    const { issued } = await loginOf(name)
    expect(issued.length).toBeGreaterThan(4)
    const search = `env; for v in "$@"; do grep -rs -m1 "$v" /home/dev /etc /run /tmp /var || true; done`
    const texts = [
      await docker("exec", "-u", "0", await containerOf(id), "sh", "-c", search, "sh", ...issued),
      JSON.stringify(await admin.send("GET", "/api/v1/audit?_limit=200")),
      ...(await Promise.all(["controlplane", "relay", "web"].map((s) => logsOf(`${platform.run}-${s}-1`)))),
    ]
    for (const text of texts) for (const value of issued) expect(text.includes(value)).toBe(false)
    expect(texts[1]).toContain("mcp.login_connect")
  })

  await test.step("desfeita, a conexão para na hora e é revogada no servidor de login", async () => {
    await openServer(app, team.name, name)
    await app.getByRole("button", { name: `Desfazer a conexão a ${name}` }).click()
    await app.getByRole("button", { name: "Desfazer", exact: true }).click()
    await expect(app.getByText(`Conexão a ${name} desfeita, e o acesso, revogado`)).toBeVisible()
    expect((await loginOf(name)).live).toBe(0)
    expect((await use(id, entry, "buscar")).text).toContain("ainda não conectou a conta")
  })
})

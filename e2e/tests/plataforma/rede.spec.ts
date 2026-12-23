import { randomUUID } from "node:crypto"

import type { Page } from "@playwright/test"

import type { Api } from "../../support/api.ts"
import { openTunnel, proxyAnswer, refusalText } from "../../support/access.ts"
import { logsOf } from "../../support/docker.ts"
import { platform } from "../../support/platform.ts"
import { expect, test, type Person } from "../../support/test.ts"
import { expectConnected, openSession, sandboxAction, signIn } from "../../support/ui.ts"

/** O que a instalação libera (platform/compose.yml) e um servidor que ela não libera. */
const ALLOWED = "git.example.com"
const OUTSIDE = "github.example.com"
/** Liberado, mas o nome aponta para o banco da plataforma. */
const INSIDE = "interno.example.com"
/** Da rede da empresa, e liberado só pelo curinga .interna.example.com. */
const WILDCARD = "pacotes.interna.example.com"
/** O prazo que a tela promete, com folga para uma máquina ocupada. */
const APPLIED = { timeout: 30_000 }

/**
 * Um blueprint só da pessoa, igual ao do catálogo, salvo o que vier em changes. O nome é único:
 * todos veem os blueprints de todos, e a cópia de outro cenário teria o mesmo.
 */
async function ownBlueprint(person: Person, changes: object = {}) {
  const { id } = await person.api.send<{ id: string }>("POST", "/api/v1/blueprints/linux-claude/duplicate")
  const { devcontainer } = await person.api.send<{ devcontainer: string }>("GET", `/api/v1/blueprints/${id}`)
  const name = `Rede ${randomUUID().slice(0, 8)}`
  await person.api.send("PUT", `/api/v1/blueprints/${id}`, {
    devcontainer: JSON.stringify({ ...JSON.parse(devcontainer), name, ...changes }),
    dockerfile: "",
    baseVersion: 0,
  })
  return { id, name }
}

const restrict = (person: Person, id: string, hosts: string[]) =>
  person.api.send("PUT", `/api/v1/blueprints/${id}/network`, { hosts, revision: 0 })

/** A primeira lista espera a plataforma ver, pelo tráfego, que reconhece as sandboxes. */
const identified = (admin: Api) =>
  expect
    .poll(async () => (await admin.send<{ state: string }>("GET", "/api/v1/network/identity")).state, APPLIED)
    .toBe("ok")

async function openSettings(page: Page, section: string) {
  await page.getByRole("button", { name: "Configurações" }).click()
  await page.getByRole("button", { name: section, exact: true }).click()
}

test("a lista de um blueprint vale só para as sandboxes dele, também nas abertas", async ({ app, person, admin }) => {
  test.setTimeout(150_000)
  const blueprint = await ownBlueprint(person)
  const [open, closed] = await Promise.all([
    person.createSandbox({ title: "Aberta" }),
    person.createSandbox({ title: "Fechada", blueprint: blueprint.id }),
  ])
  expect(await proxyAnswer(closed.id, ALLOWED), "antes da lista").toBe(200)
  const [kept, cut] = [await openTunnel(open.id, ALLOWED), await openTunnel(closed.id, ALLOWED)]

  await identified(admin)
  await test.step("a dona deixa a lista vazia, pela tela", async () => {
    await openSettings(app, "Blueprints")
    await app.getByRole("button", { name: `Abrir blueprint ${blueprint.name}`, exact: true }).click()
    await app.getByRole("radio", { name: "Só estes destinos" }).click()
    await expect(app.getByText(/^Nenhum destino\. As sandboxes só falam/)).toBeVisible()
    await app.getByRole("button", { name: "Salvar rede" }).click()
    await expect(app.getByText("Rede do blueprint salva")).toBeVisible()
  })

  await expect.poll(() => cut.closed(), { ...APPLIED, message: "a conexão aberta é cortada" }).toBe(true)
  expect(await proxyAnswer(closed.id, ALLOWED)).toBe(403)
  expect(await refusalText(closed.id, ALLOWED)).toContain(`${ALLOWED} está fora da lista do blueprint desta sandbox`)
  expect(await proxyAnswer(open.id, ALLOWED), "a outra sandbox").toBe(200)
  expect(kept.closed(), "a conexão da outra sandbox").toBe(false)
})

test("a pessoa pede um destino recusado, quem administra aprova e depois encerra", async ({ app, person, newPerson, browser }) => {
  test.setTimeout(180_000)
  const boss = await newPerson("Caio", "admin")
  const blueprint = await ownBlueprint(person)
  const { id } = await person.createSandbox({ title: "Integração", blueprint: blueprint.id })
  expect(await proxyAnswer(id, OUTSIDE)).toBe(403)
  expect(await refusalText(id, OUTSIDE)).toContain(`${OUTSIDE} não está liberado pela organização`)

  await test.step("a sandbox mostra a recusa, e a pessoa pede", async () => {
    await expectConnected(app, "Integração")
    await app.getByRole("button", { name: "1 destino recusado em Integração" }).click({ timeout: 60_000 })
    const dialog = app.getByRole("dialog", { name: "Destinos recusados" })
    await dialog.getByRole("button", { name: `Pedir liberação de ${OUTSIDE}` }).click()
    await dialog.getByLabel("Para que serve").fill("Baixar as bibliotecas internas")
    await dialog.getByRole("button", { name: "Enviar pedido" }).click()
    await expect(dialog.getByRole("button", { name: `Retirar o pedido de ${OUTSIDE}` })).toBeVisible()
  })
  expect(await proxyAnswer(id, OUTSIDE), "pedir não libera").toBe(403)

  const context = await browser.newContext()
  try {
    const admin = await context.newPage()
    await signIn(admin, boss)
    await openSettings(admin, "Rede")
    await test.step("quem administra aprova, e vale sem reiniciar", async () => {
      await admin.getByRole("button", { name: `Aprovar ${OUTSIDE} para o blueprint ${blueprint.name}` }).click()
      await admin.getByRole("button", { name: "Aprovar pedido" }).click()
      await expect(admin.getByText(`${OUTSIDE} liberado para o blueprint ${blueprint.name}.`)).toBeVisible()
      await expect.poll(() => proxyAnswer(id, OUTSIDE), APPLIED).toBe(200)
    })
    await test.step("outro blueprint continua sem o destino", async () => {
      const other = await person.createSandbox({ title: "Outra" })
      expect(await proxyAnswer(other.id, OUTSIDE)).toBe(403)
    })
    await test.step("quem administra encerra, e o acesso para", async () => {
      await admin.getByRole("button", { name: `Encerrar ${OUTSIDE} no blueprint ${blueprint.name}` }).click()
      await admin.getByRole("button", { name: "Encerrar", exact: true }).click()
      await expect.poll(() => proxyAnswer(id, OUTSIDE), APPLIED).toBe(403)
    })
  } finally {
    await context.close()
  }
})

test("um nome liberado que aponta para a rede da plataforma é recusado, e o git interno continua", async ({ app, person }) => {
  const { id } = await person.createSandbox({ title: "Curiosa" })
  // O git simulado também tem um endereço de rede interna, mas foi liberado pelo nome exato.
  expect(await proxyAnswer(id, ALLOWED), "o git da empresa").toBe(200)
  expect(await proxyAnswer(id, INSIDE)).toBe(403)
  const text = await refusalText(id, INSIDE)
  expect(text).toContain(`${INSIDE} está liberado, mas aponta para um endereço da rede interna`)
  expect(text, "o endereço não chega à sandbox").not.toMatch(/\d+\.\d+\.\d+\.\d+/)

  await expectConnected(app, "Curiosa")
  await app.getByRole("button", { name: "1 destino recusado em Curiosa" }).click({ timeout: 60_000 })
  const dialog = app.getByRole("dialog", { name: "Destinos recusados" })
  await expect(dialog.getByText(/aponta para a rede interna.*fale com quem administra/)).toBeVisible()
  await expect(dialog.getByRole("button", { name: /Pedir liberação|Incluir/ })).toHaveCount(0)

  const refusals = (await logsOf(`${platform.run}-egress-1`)).split("\n").filter((line) => line.includes("denied_internal_address"))
  expect(refusals.join("\n"), "quem administra acha o endereço no registro do proxy").toMatch(/"endereco":"\d+\.\d+\.\d+\.\d+"/)
})

test("trocar de blueprint pelo agente não amplia a rede", async ({ app, person, admin }) => {
  test.setTimeout(150_000)
  // Menor que o do catálogo: o agente só troca por um com mais recursos.
  const blueprint = await ownBlueprint(person, { hostRequirements: { memory: "1gb" } })
  const before = await person.createSandbox({ title: "Contida", blueprint: blueprint.id })
  expect(await proxyAnswer(before.id, ALLOWED), "antes da lista").toBe(200)
  await identified(admin)
  await restrict(person, blueprint.id, [])
  await expect.poll(() => proxyAnswer(before.id, ALLOWED), APPLIED).toBe(403)

  await expectConnected(app, "Contida")
  const terminal = await openSession(app, "Contida", "troca")
  await terminal.type("mudar linux-claude")
  const moved = async () => {
    const { results } = await person.api.send<{ results: { id: string; state: string; connected: boolean }[] }>("GET", "/api/v1/sandboxes")
    return results.find((s) => s.id !== before.id && s.state === "running" && s.connected)?.id
  }
  await expect.poll(moved, { message: "a sandbox nova conecta", timeout: 60_000 }).toBeTruthy()
  const after = (await moved())!

  // Ela costuma ficar com o endereço da anterior, e o proxy lembra de quem ele era por 2 segundos.
  await expect.poll(() => refusalText(after, ALLOWED), APPLIED).toContain("ela veio de um blueprint mais restrito")
  expect(await proxyAnswer(after, ALLOWED), "o blueprint novo não tem lista, a sandbox sim").toBe(403)
  const direct = await person.createSandbox({ title: "Direta" })
  expect(await proxyAnswer(direct.id, ALLOWED), "criada pela pessoa no mesmo blueprint").toBe(200)

  await test.step("a tela explica o que aconteceu", async () => {
    await expect
      .poll(async () => (await person.api.send<{ blocks: unknown[] }>("GET", `/api/v1/sandboxes/${after}/network`)).blocks.length, APPLIED)
      .toBe(1)
    await sandboxAction(app, "Contida", "Destinos recusados")
    await expect(app.getByRole("dialog").getByText(/guarda o alcance que tinha lá/)).toBeVisible()
  })
})

/** Um time só deste cenário, com a pessoa nele. */
async function ownTeam(admin: Api, person: Person) {
  const name = `Rede ${randomUUID().slice(0, 8)}`
  const { id } = await admin.send<{ id: string }>("POST", "/api/v1/teams", { name })
  await admin.send("POST", `/api/v1/teams/${id}/members`, { email: person.email, role: "member" })
  const { id: userId } = await person.api.send<{ id: string }>("GET", "/api/v1/me")
  return { id, name, userId }
}

test("o destino de um time vale para as sandboxes dele, não para a pessoal, e acaba quando a pessoa sai", async ({
  app,
  person,
  newPerson,
  admin,
  browser,
}) => {
  test.setTimeout(180_000)
  const boss = await newPerson("Caio", "admin")
  const team = await ownTeam(admin, person)
  const context = await browser.newContext()
  try {
    const [shared, personal] = await Promise.all([
      person.createSandbox({ title: "Do time", teamId: team.id }),
      person.createSandbox({ title: "Pessoal" }),
    ])
    expect(await proxyAnswer(shared.id, OUTSIDE)).toBe(403)

    await test.step("a pessoa pede pelo time, na tela dele", async () => {
      await app.reload() // entrou no time depois de abrir a página
      await openSettings(app, "Times")
      await app.getByRole("button", { name: new RegExp(`^${team.name}`) }).click()
      await app.getByRole("button", { name: "Pedir destino" }).click()
      await app.getByLabel("Destino", { exact: true }).fill(`https://${OUTSIDE}/v2`)
      await app.getByLabel("Para que serve").fill("Baixar as imagens do time")
      await app.getByRole("button", { name: "Enviar pedido" }).click()
      await expect(app.getByRole("button", { name: `Retirar o pedido de ${OUTSIDE}` })).toBeVisible()
    })
    await test.step("quem administra aprova, e vale só no time, sem reiniciar", async () => {
      const page = await context.newPage()
      await signIn(page, boss)
      await openSettings(page, "Rede")
      await page.getByRole("button", { name: `Aprovar ${OUTSIDE} para o time ${team.name}` }).click()
      await page.getByRole("button", { name: "Aprovar pedido" }).click()
      await expect(page.getByText(`${OUTSIDE} liberado para o time ${team.name}.`)).toBeVisible()
      await expect.poll(() => proxyAnswer(shared.id, OUTSIDE), APPLIED).toBe(200)
      expect(await proxyAnswer(personal.id, OUTSIDE), "a pessoal de quem é do time").toBe(403)
    })
    await test.step("a pessoa sai do time, e a conexão aberta cai", async () => {
      const tunnel = await openTunnel(shared.id, OUTSIDE)
      await admin.send("DELETE", `/api/v1/teams/${team.id}/members/${team.userId}`)
      await expect.poll(() => tunnel.closed(), APPLIED).toBe(true)
      expect(await proxyAnswer(shared.id, OUTSIDE)).toBe(403)
      expect((await person.api.fetch("GET", `/api/v1/teams/${team.id}/network`)).status()).toBe(404)
    })
  } finally {
    await context.close()
    await admin.send("DELETE", `/api/v1/teams/${team.id}`) // leva as liberações e os pedidos
  }
})

test("um serviço da empresa liberado por curinga é pedido pelo nome completo", async ({ app, person, newPerson, browser }) => {
  test.setTimeout(180_000)
  const boss = await newPerson("Caio", "admin")
  const blueprint = await ownBlueprint(person)
  const { id } = await person.createSandbox({ title: "Pacotes", blueprint: blueprint.id })
  expect(await proxyAnswer(id, WILDCARD)).toBe(403)
  const text = await refusalText(id, WILDCARD)
  expect(text).toContain("peça o nome completo")
  expect(text, "o endereço não chega à sandbox").not.toMatch(/\d+\.\d+\.\d+\.\d+/)

  await test.step("a pessoa pede o nome completo, sem ver o endereço", async () => {
    await expectConnected(app, "Pacotes")
    await app.getByRole("button", { name: "1 destino recusado em Pacotes" }).click({ timeout: 60_000 })
    const dialog = app.getByRole("dialog", { name: "Destinos recusados" })
    await dialog.getByRole("button", { name: `Pedir o nome completo ${WILDCARD}` }).click()
    await dialog.getByLabel("Para que serve").fill("Baixar os pacotes da empresa")
    await dialog.getByRole("button", { name: "Enviar pedido" }).click()
    await expect(dialog.getByRole("button", { name: `Retirar o pedido de ${WILDCARD}` })).toBeVisible()
    await expect(dialog).not.toContainText(/\d+\.\d+\.\d+\.\d+/)
  })
  const context = await browser.newContext()
  try {
    const page = await context.newPage()
    await signIn(page, boss)
    await openSettings(page, "Rede")
    const row = page.getByRole("listitem").filter({ hasText: blueprint.name })
    await expect(row.getByRole("note")).toContainText("Leva à rede interna da empresa")
    await row.getByRole("button", { name: `Aprovar ${WILDCARD} para o blueprint ${blueprint.name}` }).click()
    await page.getByRole("button", { name: "Aprovar pedido" }).click()
    await expect.poll(() => proxyAnswer(id, WILDCARD), APPLIED).toBe(200)

    await test.step("encerrar corta a conexão aberta, embora o curinga ainda cubra o nome", async () => {
      const tunnel = await openTunnel(id, WILDCARD)
      await page.getByRole("button", { name: `Encerrar ${WILDCARD} no blueprint ${blueprint.name}` }).click()
      expect(tunnel.closed(), "antes de encerrar").toBe(false)
      await page.getByRole("button", { name: "Encerrar", exact: true }).click()
      await expect.poll(() => tunnel.closed(), APPLIED).toBe(true)
      expect(await refusalText(id, WILDCARD)).toContain("peça o nome completo")
    })
  } finally {
    await context.close()
    await boss.api.fetch("DELETE", `/api/v1/network/grants/${blueprint.id}/${WILDCARD}`)
  }
})

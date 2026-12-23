import { randomUUID } from "node:crypto"

import { containerOf, proxyAnswer } from "../../support/access.ts"
import { docker } from "../../support/docker.ts"
import { PipelineRepo } from "../../support/pipeline.ts"
import { uploadsToScm } from "../../support/scm.ts"
import { expect, test, type Person } from "../../support/test.ts"
import type { Api } from "../../support/api.ts"
import { openSession } from "../../support/ui.ts"

/** Liberado, mas o nome aponta para o banco da plataforma. */
const INSIDE = "interno.example.com"
/** A aplicação que o agente estaria fazendo: o botão responde ao clique. */
const PAGE = `<title>Loja</title><h1>Carrinho</h1><button onclick="this.textContent='Finalizado'">Comprar</button>`

interface Print {
  id: string
  title?: string
  url: string
  mediaType: string
}

/** Muda a regra da organização: se o agente pode publicar prints sozinho. */
async function letAgentPublish(admin: Api, publishPrints: boolean) {
  const { name, policy } = await admin.send<{ name: string; policy: { sandbox?: object } }>("GET", "/api/v1/organization")
  await admin.send("PUT", "/api/v1/organization", { name, policy: { ...policy, sandbox: { ...policy.sandbox, publishPrints } } })
}

/** Serve PAGE em localhost:3000, dentro da sandbox. */
async function serveShop(sandbox: string) {
  const container = await containerOf(sandbox)
  await docker("exec", container, "sh", "-c", `mkdir /tmp/loja && printf %s "$1" > /tmp/loja/index.html`, "sh", PAGE)
  await docker("exec", "-d", container, "python3", "-m", "http.server", "3000", "--bind", "127.0.0.1", "-d", "/tmp/loja")
}

/** Um blueprint só da pessoa, com o navegador ligado. O nome é único: todos veem os de todos. */
async function browserBlueprint(person: Person) {
  const { id } = await person.api.send<{ id: string }>("POST", "/api/v1/blueprints/linux-claude/duplicate")
  const { devcontainer } = await person.api.send<{ devcontainer: string }>("GET", `/api/v1/blueprints/${id}`)
  const file = JSON.parse(devcontainer)
  file.name = `Navegador ${randomUUID().slice(0, 8)}`
  file.customizations["remote-agents"].browser = true
  await person.api.send("PUT", `/api/v1/blueprints/${id}`, { devcontainer: JSON.stringify(file), dockerfile: "", baseVersion: 0 })
  return id
}

test("o agente testa a aplicação no navegador da sandbox, e só o dono vê o print", async ({ app, person, admin, newPerson }) => {
  test.setTimeout(150_000)
  const title = `Loja ${randomUUID().slice(0, 6)}`
  const { id } = await person.createSandbox({ title, blueprint: await browserBlueprint(person) })
  const prints = async () => (await person.api.send<{ results: Print[] }>("GET", `/api/v1/sandboxes/${id}/prints`)).results
  await serveShop(id)
  const terminal = await openSession(app, title, "navegar")

  await test.step("abre, clica e tira um print", async () => {
    await terminal.type('usar browser_open {"url":"http://localhost:3000/?token=nao-guardar"}')
    await terminal.expectText("Título: Loja")
    await terminal.type('usar browser_click {"target":"button"}')
    await terminal.type("usar browser_read {}")
    await terminal.expectText("Finalizado")
    await terminal.type("usar browser_screenshot {}")
    await expect.poll(async () => (await prints()).length, { message: "o print chega ao dono", timeout: 30_000 }).toBe(1)
  })
  const [print] = await prints()
  expect(print, "a consulta do endereço fica de fora").toMatchObject({ title: "Loja", url: "http://localhost:3000/" })

  await test.step("o navegador não é atalho para a rede interna", async () => {
    expect(await proxyAnswer(id, INSIDE)).toBe(403)
    await terminal.type(`usar browser_open {"url":"https://${INSIDE}/"}`)
    await terminal.expectText("proxy de saída recusou")
  })

  await test.step("ninguém mais vê o print, nem quem administra", async () => {
    const other = await newPerson("Bia")
    for (const api of [admin, other.api]) {
      for (const path of ["", `/${print.id}`]) {
        const answer = await api.fetch("GET", `/api/v1/sandboxes/${id}/prints${path}`)
        expect([403, 404]).toContain(answer.status())
      }
    }
  })

  await test.step("o dono vê e apaga na sessão", async () => {
    await app.getByRole("button", { name: /^Mudanças/ }).click()
    await app.getByRole("tab", { name: /^Prints/ }).click()
    await app.getByRole("button", { name: /localhost:3000/ }).click()
    const image = app.getByRole("img", { name: "Print de Loja" })
    await expect.poll(() => image.evaluate((img: HTMLImageElement) => img.naturalWidth)).toBeGreaterThan(300)
    await app.getByRole("button", { name: "Apagar print" }).click()
    await app.getByRole("button", { name: "Apagar", exact: true }).click()
    await expect(app.getByText("Nenhum print guardado.")).toBeVisible()
    expect(await prints()).toEqual([])
  })
})

test.describe("prints no MR", () => {
  test.afterEach(({ admin }) => letAgentPublish(admin, false))

  test("o agente publica no MR só o que o gatilho deixa, e o dono, o que escolher", async ({ app, person, admin }) => {
    test.setTimeout(300_000)
    const options = { blueprint: await browserBlueprint(person), prints: { max: 1, audience: "public" } }
    await letAgentPublish(admin, true)
    const repo = await PipelineRepo.create(person, "prints", options)
    await repo.start(`Vitrine ${randomUUID().slice(0, 6)}`)
    const { id, title } = await repo.sandbox()
    await serveShop(id)
    const prints = async () => (await person.api.send<{ results: Print[] }>("GET", `/api/v1/sandboxes/${id}/prints`)).results
    const notes = async () => (await repo.change()).notes.map((n) => n.body).filter((body) => body.includes("/uploads/"))
    const publish = (print: Print) => repo.say(`[eco: usar publish_screenshot {"print":"${print.id}","alt":"Carrinho @todos"}]`)

    await test.step("o agente tira dois prints e publica um", async () => {
      await repo.say('[eco: usar browser_open {"url":"http://localhost:3000/"}]')
      for (const count of [1, 2]) {
        await repo.say("[eco: usar browser_screenshot {}]")
        await expect.poll(async () => (await prints()).length, { message: `o print ${count}`, timeout: 60_000 }).toBe(count)
      }
      await publish((await prints())[1])
      await expect.poll(async () => (await notes()).length, { message: "o comentário com o print", timeout: 60_000 }).toBe(1)
      const [note] = await notes()
      expect(note).toMatch(/^!\[Carrinho todos\]\(\/uploads\/[0-9a-f]{32}\/print-[0-9a-f]+\.(png|jpeg)\)/)
      expect(note).toContain("Agente: ")
      const sent = (await uploadsToScm()).filter((u) => u.project === "acme/vitrine")
      expect(sent).toHaveLength(1)
      expect(sent[0].start).toMatch(/^(89504e47|ffd8ff)/)
    })

    const [second] = await prints()
    await test.step("o dono publica o outro, sabendo que qualquer pessoa o verá", async () => {
      await publish(second) // acima do limite do gatilho: nada sai
      const terminal = await openSession(app, title, "conferir")
      await terminal.expectText("eco pronto")
      await app.getByRole("button", { name: /^Mudanças/ }).click()
      await app.getByRole("tab", { name: /^Prints/ }).click()
      await expect(app.getByText(/^Publicado em !/)).toHaveCount(1)
      await app.getByRole("button", { name: /localhost:3000/ }).first().click()
      await app.getByRole("button", { name: "Publicar", exact: true }).click()
      await expect(app.getByText("qualquer pessoa na internet vê a imagem")).toBeVisible()
      await app.getByLabel("Descrição da imagem").fill("Antes da compra")
      await app.getByRole("button", { name: /^Publicar em !/ }).click()
      await expect(app.getByRole("link", { name: /^Publicado em !/ })).toBeVisible()
      const all = await notes()
      expect(all, "o agente não passou do limite dele").toHaveLength(2)
      expect(all[1]).toContain("![Antes da compra](/uploads/")
      expect(all[1]).not.toContain("Agente: ")
    })

    await test.step("quem administra não publica o print de outra pessoa", async () => {
      const answer = await admin.fetch("POST", `/api/v1/sandboxes/${id}/prints/${second.id}/publish`, { number: 1, audience: "public" })
      expect([403, 404]).toContain(answer.status())
    })

    await test.step("fechada a regra, que é o padrão, nenhum gatilho liga isso", async () => {
      await letAgentPublish(admin, false)
      const trigger = { repoUrl: "https://git.example.com/acme/vitrine.git", label: "agent", ...options }
      expect((await person.api.fetch("POST", "/api/v1/triggers", trigger)).status()).toBe(403)
    })
  })
})

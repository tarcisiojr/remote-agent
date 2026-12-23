import { randomUUID } from "node:crypto"

import { containerOf, proxyAnswer } from "../../support/access.ts"
import { docker } from "../../support/docker.ts"
import { expect, test, type Person } from "../../support/test.ts"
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
  const container = await containerOf(id)
  await docker("exec", container, "sh", "-c", `mkdir /tmp/loja && printf %s "$1" > /tmp/loja/index.html`, "sh", PAGE)
  await docker("exec", "-d", container, "python3", "-m", "http.server", "3000", "--bind", "127.0.0.1", "-d", "/tmp/loja")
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

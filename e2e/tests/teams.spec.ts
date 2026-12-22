import type { Page } from "@playwright/test"

import { expect, test, type Person } from "../support/test.ts"
import { expectConnected, sandboxHeading } from "../support/ui.ts"

const TITLE = "Relatório do time"

/** Troca quem usa a página, sem passar pela tela de login. */
async function enterAs(page: Page, person: Person) {
  await page.context().clearCookies()
  await page.context().addCookies((await person.api.http.storageState()).cookies)
  await page.goto("/")
  await expect(page.getByRole("button", { name: "Configurações" })).toBeVisible()
}

async function openTeams(page: Page) {
  await page.getByRole("button", { name: "Configurações" }).click()
  await page
    .getByRole("navigation", { name: "Seções das configurações" })
    .getByRole("button", { name: "Times", exact: true })
    .click()
}

// A regra que o teste liga vale para a organização inteira.
test.afterEach(async ({ admin }) => {
  const { name, policy } = await admin.send<{ name: string; policy: object }>("GET", "/api/v1/organization")
  await admin.send("PUT", "/api/v1/organization", { name, policy: { ...policy, maintainersEdit: false } })
})

test("um time vê a sandbox de quem a criou, e só a dona entra nela", async ({ page, newPerson }) => {
  const [boss, ana, duda, bia, caio] = [
    await newPerson("Gil", "admin"),
    await newPerson("Ana"),
    await newPerson("Duda"),
    await newPerson("Bia"),
    await newPerson("Caio"),
  ]
  const team = `Dados ${ana.email.slice(4, 12)}`

  await test.step("o administrador monta o time", async () => {
    await enterAs(page, boss)
    await openTeams(page)
    await page.getByRole("button", { name: "Novo time" }).click()
    await page.getByLabel("Nome do time").fill(team)
    await page.getByRole("button", { name: "Criar time" }).click()
    await page.getByRole("button", { name: new RegExp(`^${team}`) }).click()
    const add = page.getByRole("form", { name: `Incluir pessoa em ${team}` })
    const members = page.getByRole("list", { name: `Membros de ${team}` })
    for (const [person, role] of [
      [ana, "Membro"],
      [duda, "Membro"],
      [bia, "Maintainer"],
    ] as const) {
      await add.getByLabel("E-mail").fill(person.email)
      await add.getByRole("combobox").click()
      await page.getByRole("option", { name: role }).click()
      await add.getByRole("button", { name: "Incluir" }).click()
      await expect(members.getByText(person.email)).toBeVisible()
    }
  })

  const id = await test.step("a dona cria a sandbox para o time", async () => {
    await enterAs(page, ana)
    await page.getByRole("button", { name: "Nova sandbox" }).click()
    await page.getByLabel("Do que se trata").fill(TITLE)
    await page.getByRole("combobox", { name: "Quem vê" }).click()
    await page.getByRole("option", { name: `Time ${team}` }).click()
    await page.getByRole("button", { name: "Criar sandbox" }).click()
    await expectConnected(page, TITLE)
    const { results } = await ana.api.send<{ results: { id: string }[] }>("GET", "/api/v1/sandboxes")
    await ana.api.send("POST", `/api/v1/sandboxes/${results[0].id}/sessions`, { name: "privada" })
    return results[0].id
  })
  const base = `/api/v1/sandboxes/${id}`
  const status = async (person: Person, method: string, path: string, body?: unknown) =>
    (await person.api.fetch(method, path, body)).status()

  await test.step("a colega vê que ela existe, sem entrar nem mudar", async () => {
    await enterAs(page, duda)
    await expect(page.getByText("Só Ana abre as sessões desta sandbox.")).toBeVisible()
    await expect(page.getByRole("button", { name: `Nova sessão em ${TITLE}` })).toHaveCount(0)
    await expect(page.getByText("privada")).toHaveCount(0)
    await page.getByRole("button", { name: `Ações de ${TITLE}` }).click()
    await expect(page.getByRole("menuitem")).toHaveText(["Só o dono altera esta sandbox"])
    expect(await status(duda, "POST", `${base}/suspend`)).toBe(404)
    expect(await status(duda, "DELETE", base)).toBe(404)
  })

  await test.step("ninguém além da dona entra, nem maintainer nem administrador", async () => {
    for (const person of [duda, bia, boss]) {
      expect(await status(person, "GET", base), person.name).toBe(200)
      for (const [method, path, body] of [
        ["GET", `${base}/changes`],
        ["GET", `${base}/sessions/privada/terminal`],
        ["POST", `${base}/sessions`, { name: "invasora" }],
        ["POST", `${base}/uploads?name=x.txt`, "x"],
        ["POST", `${base}/previews`, { port: 8080 }],
      ] as const) {
        expect(await status(person, method, path, body), `${person.name} em ${method} ${path}`).toBe(404)
      }
    }
  })

  await test.step("quem é de fora não sabe que ela existe", async () => {
    await enterAs(page, caio)
    await expect(page.getByText(TITLE)).toHaveCount(0)
    expect(await status(caio, "GET", base)).toBe(404)
  })

  const { teams } = await bia.api.send<{ teams: { id: string }[] }>("GET", "/api/v1/me")
  const task = {
    name: `Rotina ${team}`,
    repoUrl: "",
    blueprint: "auto",
    agent: "",
    permissionMode: "default",
    instructions: "Atualize o relatório",
    cron: "0 9 1 1 *",
    timeZone: "UTC",
    paused: false,
    teamId: teams[0].id,
  }
  const schedule = await ana.api.send<{ id: string }>("POST", "/api/v1/schedules", task)
  const routine = `/api/v1/schedules/${schedule.id}`
  const openAutomation = async () => {
    await page.getByRole("button", { name: "Configurações" }).click()
    await page
      .getByRole("navigation", { name: "Seções das configurações" })
      .getByRole("button", { name: "Automação", exact: true })
      .click()
    await expect(page.getByText(task.name)).toBeVisible()
  }

  await test.step("a maintainer suspende, mas não age com a conta da dona", async () => {
    await enterAs(page, bia)
    await page.getByRole("button", { name: `Ações de ${TITLE}` }).click()
    await page.getByRole("menuitem", { name: "Suspender" }).click()
    await expect(sandboxHeading(page, TITLE)).toContainText("suspensa", { timeout: 30_000 })
    await page.getByRole("button", { name: `Ações de ${TITLE}` }).click()
    await expect(page.getByRole("menuitem")).toHaveText(["Apagar sandbox"])
    await page.keyboard.press("Escape")
    expect(await status(bia, "POST", `${base}/resume`)).toBe(404)
    await openAutomation()
    await page.getByRole("button", { name: `Mais ações de ${task.name}` }).click()
    await expect(page.getByRole("menuitem")).toHaveText(["Duplicar", "Remover"])
    await page.keyboard.press("Escape")
    await expect(page.getByRole("button", { name: `Editar ${task.name}` })).toHaveCount(0)
    await expect(page.getByRole("button", { name: `Executar ${task.name} agora` })).toHaveCount(0)
    expect(await status(bia, "PUT", routine, { ...task, instructions: "Outra coisa" })).toBe(404)
    expect(await status(bia, "POST", `${routine}/run`)).toBe(404)
  })

  await test.step("com a regra ligada, ela age, mas não troca repositório nem blueprint", async () => {
    await enterAs(page, boss)
    await openTeams(page)
    const rule = page.getByRole("switch", { name: "Maintainers agem no que é dos colegas de time" })
    await expect(rule).not.toBeChecked()
    await rule.click()
    await expect(rule).toBeChecked()

    await enterAs(page, bia)
    await openAutomation()
    await page.getByRole("button", { name: `Editar ${task.name}` }).click()
    await expect(page.getByText(/só Ana troca/)).toBeVisible()
    await expect(page.getByLabel("Repositório (opcional)")).toHaveCount(0)
    await page.getByLabel("O que o agente deve fazer").fill("Atualize o resumo")
    await page.getByRole("button", { name: "Salvar", exact: true }).click()
    await expect(page.getByText("Tarefa alterada")).toBeVisible()
    const edited = { ...task, instructions: "Atualize o resumo" }
    for (const change of [
      { repoUrl: "https://github.com/acme/outro" },
      { blueprint: "linux-claude" },
      { permissionMode: "bypassPermissions" },
    ]) {
      expect(await status(bia, "PUT", routine, { ...edited, ...change }), JSON.stringify(change)).toBe(404)
    }
    expect(await status(bia, "POST", `${base}/resume`)).toBeLessThan(300)
    expect(await status(bia, "GET", `${base}/changes`)).toBe(404)
  })

  await test.step("a maintainer cuida dos membros do time", async () => {
    await enterAs(page, bia)
    await openTeams(page)
    await page.getByRole("button", { name: new RegExp(`^${team}`) }).click()
    await expect(page.getByLabel("Nome do time")).toHaveCount(0)
    await page.getByRole("button", { name: "Tirar Duda do time" }).click()
    await page.getByRole("alertdialog").getByRole("button", { name: "Tirar do time" }).click()
    await expect(page.getByText(duda.email)).toHaveCount(0)
    expect(await status(duda, "GET", base)).toBe(404)
  })

  await test.step("sem o time, a sandbox volta a ser só da dona", async () => {
    expect(await status(bia, "DELETE", `/api/v1/teams/${teams[0].id}`)).toBe(404)
    await boss.api.send("DELETE", `/api/v1/teams/${teams[0].id}`)
    expect(await status(bia, "GET", base)).toBe(404)
    expect((await ana.api.sandbox(id)).title).toBe(TITLE)
  })
})

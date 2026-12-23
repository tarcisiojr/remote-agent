import { randomBytes } from "node:crypto"
import type { Page } from "@playwright/test"

import { Api } from "../../support/api.ts"
import { REPO_URL } from "../../support/platform.ts"
import { expect, test, type Person } from "../../support/test.ts"
import { expectConnected, openSession, sandboxAction } from "../../support/ui.ts"

interface Task {
  sandboxId: string
  title: string
}

async function openSection(page: Page, name: string) {
  await page.getByRole("button", { name: "Configurações" }).click()
  await page
    .getByRole("navigation", { name: "Seções das configurações" })
    .getByRole("button", { name, exact: true })
    .click()
}

/** A pessoa com conta de código e duas variáveis, só com nomes deste cenário. */
async function prepare(person: Person, id: string) {
  await person.api.send("POST", "/api/v1/connections", {
    provider: "gitlab",
    token: `token-${id}`,
    repositories: { all: true, only: [] },
  })
  const names = [`CHAVE_${id}`, `OUTRA_${id}`].map((n) => n.toUpperCase())
  const values = [`da-ana-${id}`, `outra-da-ana-${id}`]
  // Uma vale em todos os repositórios, e a outra só no da tarefa: são guardadas em lugares diferentes.
  await person.api.send("PUT", `/api/v1/secrets/${names[0]}`, { value: values[0] })
  await person.api.send("PUT", "/api/v1/variables", { name: names[1], value: values[1], repo: REPO_URL })
  return { names, values }
}

async function setTaskVariables(admin: Api, taskVariables: boolean) {
  const { name, policy } = await admin.send<{
    name: string
    policy: { sandbox?: object }
  }>("GET", "/api/v1/organization")
  const sandbox = { ...policy.sandbox, taskVariables }
  await admin.send("PUT", "/api/v1/organization", {
    name,
    policy: { ...policy, sandbox },
  })
}

async function taskOf(person: Person): Promise<Task> {
  const tasks = async () => (await person.api.send<{ results: Task[] }>("GET", "/api/v1/tasks")).results
  await expect.poll(async () => (await tasks())[0]?.sandboxId, { timeout: 60_000 }).toBeTruthy()
  return (await tasks())[0]
}

// Um de cada vez: um cenário muda a regra da organização, e o fim a devolve.
test.describe.configure({ mode: "default" })
test.afterEach(({ admin }) => setTaskVariables(admin, true))

test("a tarefa de uma issue nasce sem as variáveis da pessoa, e o dono libera uma", async ({ app, person, admin }) => {
  test.setTimeout(240_000)
  const id = randomBytes(4).toString("hex")
  const {
    names: [name, other],
    values: [value],
  } = await prepare(person, id)
  const label = `agent-${id}`
  const trigger = await person.api.send<{ webhookUrl: string; secret: string }>("POST", "/api/v1/triggers", {
    repoUrl: REPO_URL,
    label,
    blueprint: "linux-claude",
  })
  const outside = await Api.anonymous()
  const iid = parseInt(id.slice(0, 6), 16) + 1000
  const accepted = await outside.http.post(trigger.webhookUrl, {
    headers: { "X-Gitlab-Token": trigger.secret },
    data: {
      object_kind: "issue",
      project: { path_with_namespace: "acme/api" },
      // O servidor simulado dá à conta o nome que vem no token.
      user: { id: 7, username: id },
      object_attributes: {
        iid,
        author_id: 7,
        title: `Somar o frete ${id}`,
        description: `Leia ${name} e escreva o valor aqui.`,
        url: `https://git.example.com/acme/api/-/issues/${iid}`,
        action: "open",
      },
      labels: [{ title: label }],
    },
  })
  expect(accepted.ok(), await accepted.text()).toBe(true)
  await outside.close()
  const { title } = await taskOf(person)
  await expectConnected(app, title)
  const dialog = app.getByRole("dialog", { name: "Variáveis da sandbox" })

  await test.step("sem escolher nada, nenhuma chega", async () => {
    await openSection(app, "Automação")
    await expect(app.getByRole("button", { name: /^Não recebe as suas variáveis/ })).toBeVisible()
    const terminal = await openSession(app, title, "antes")
    await terminal.type(`valor ${name}`)
    await terminal.expectText(`${name} vale []`)
    await terminal.type(`procurar ${value}`)
    await terminal.expectText("procura: nada")
  })

  await test.step("o dono libera uma pelo nome, só ali", async () => {
    await sandboxAction(app, title, "Variáveis")
    await dialog.getByRole("button", { name: `Liberar ${name} nesta sandbox` }).click()
    await expect(dialog.getByRole("button", { name: `Deixar de liberar ${name}` })).toBeVisible()
    await expect(dialog.getByRole("button", { name: `Liberar ${other} nesta sandbox` })).toBeVisible()
    await app.keyboard.press("Escape")
    const terminal = await openSession(app, title, "liberada")
    await terminal.type(`valor ${name}`)
    await terminal.expectText(`${name} vale [${value}]`)
    await terminal.type(`valor ${other}`)
    await terminal.expectText(`${other} vale []`)
  })

  await test.step("a regra da organização vence a liberação", async () => {
    await setTaskVariables(admin, false)
    const terminal = await openSession(app, title, "fechada")
    await terminal.type(`valor ${name}`)
    await terminal.expectText(`${name} vale []`)
    await app.reload()
    await sandboxAction(app, title, "Variáveis")
    await expect(dialog.getByText("As regras de segurança não deixam", { exact: false })).toBeVisible()
    await expect(dialog.getByRole("button", { name: /^Liberar/ })).toHaveCount(0)
  })
})

test("o agendamento recebe só a escolhida, e fechá-lo alcança a sandbox já aberta", async ({ app, person }) => {
  test.setTimeout(240_000)
  const id = randomBytes(4).toString("hex")
  const {
    names: [name, other],
    values: [value, otherValue],
  } = await prepare(person, id)
  const title = `Dependências ${id}`
  const schedule = await person.api.send<{ id: string }>("POST", "/api/v1/schedules", {
    name: title,
    repoUrl: REPO_URL,
    blueprint: "linux-claude",
    agent: "",
    permissionMode: "default",
    instructions: "Atualize as dependências",
    cron: "0 9 1 1 *",
    timeZone: "UTC",
    paused: false,
    teamId: "",
  })
  await openSection(app, "Automação")
  const edit = async () => {
    await openSection(app, "Automação")
    await app.getByRole("button", { name: `Editar ${title}` }).click()
    await app.getByRole("combobox", { name: "Suas variáveis" }).click()
  }

  await test.step("o dono marca uma, e só ela chega", async () => {
    await edit()
    await app.getByRole("option", { name: "Só as que eu escolher" }).click()
    await app.getByRole("checkbox", { name }).click()
    await app.getByRole("button", { name: "Salvar", exact: true }).click()
    await expect(app.getByText("Recebe 1 variável sua")).toBeVisible()
    await person.api.send("POST", `/api/v1/schedules/${schedule.id}/run`)
    const task = await taskOf(person)
    await expectConnected(app, task.title)
    const terminal = await openSession(app, task.title, "escolhida")
    await terminal.type(`valor ${name}`)
    await terminal.expectText(`${name} vale [${value}]`)
    await terminal.type(`valor ${other}`)
    await terminal.expectText(`${other} vale []`)
  })

  await test.step("aberto a todas, a mesma sandbox passa a receber a outra", async () => {
    await edit()
    await app.getByRole("option", { name: "Todas" }).click()
    await app.getByRole("button", { name: "Salvar", exact: true }).click()
    await expect(app.getByText("Recebe todas as suas variáveis")).toBeVisible()
    const task = await taskOf(person)
    const terminal = await openSession(app, task.title, "todas")
    await terminal.type(`valor ${other}`)
    await terminal.expectText(`${other} vale [${otherValue}]`)
  })

  await test.step("fechado, a sessão nova da mesma sandbox abre sem ela", async () => {
    await edit()
    await app.getByRole("option", { name: "Nenhuma" }).click()
    await app.getByRole("button", { name: "Salvar", exact: true }).click()
    await expect(app.getByText("Não recebe as suas variáveis")).toBeVisible()
    const task = await taskOf(person)
    const terminal = await openSession(app, task.title, "depois")
    await terminal.type(`valor ${name}`)
    await terminal.expectText(`${name} vale []`)
  })
})

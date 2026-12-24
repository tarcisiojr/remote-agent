import { REPO_URL } from "../support/platform.ts"
import { commitMessage, fileIn, mergeRequestText } from "../support/scm.ts"
import { expect, test } from "../support/test.ts"
import { openSession } from "../support/ui.ts"

interface Split {
  id: string
  state: string
  join?: { branch: string; summary?: string }
  parts: { key: string; state: string; sandboxId?: string }[]
}

test("o agente propõe dividir, a pessoa confirma, e as partes viram um MR só", async ({ app, person }) => {
  test.setTimeout(300_000)
  await person.api.send("POST", "/api/v1/connections", {
    provider: "gitlab",
    token: "token-ana",
    repositories: { all: true, only: [] },
  })
  const splits = async () => (await person.api.send<{ results: Split[] }>("GET", "/api/v1/splits")).results
  const sandboxes = async () => (await person.api.send<{ results: { id: string }[] }>("GET", "/api/v1/sandboxes")).results

  await person.createSandbox({ title: "Loja nova", repoUrl: REPO_URL })
  const terminal = await openSession(app, "Loja nova", "principal")
  const parts = ["Rotas", "Tela", "Textos"].map((title) => ({ title, text: "a definir" }))
  await terminal.type(`usar propose_split ${JSON.stringify({ title: "Loja dividida", parts })}`)
  await terminal.expectText("usado")

  await test.step("nada começa antes de a pessoa confirmar", async () => {
    await app.getByRole("button", { name: /Tarefas divididas/ }).click()
    await app.getByRole("button", { name: /Loja dividida/ }).click()
    await expect(app.getByRole("heading", { name: "Um agente propôs dividir esta tarefa" })).toBeVisible()
    expect((await splits())[0].state).toBe("proposed")
    expect(await sandboxes()).toHaveLength(1)
  })

  // Vale o texto que a pessoa deixou, e não o do agente.
  await app.getByLabel("O que o agente da parte 1 faz").fill("[eco: parte rotas.md]")
  await app.getByLabel("O que o agente da parte 2 faz").fill("[eco: parte tela.md]")
  await app.getByLabel("O que o agente da parte 3 faz").fill("Fique esperando")
  await app.getByRole("button", { name: "Confirmar e começar" }).click()

  const part = (name: string) => app.getByRole("article", { name, exact: true })
  await expect(part("Rotas").getByText("Pronta", { exact: true })).toBeVisible({ timeout: 90_000 })
  await expect(part("Tela").getByText("Pronta", { exact: true })).toBeVisible({ timeout: 90_000 })

  await test.step("a terceira tem a vez dela, e a pessoa segue sem ela", async () => {
    await expect.poll(async () => (await splits())[0].parts[2].state, { timeout: 120_000 }).toBe("running")
    await app.getByRole("button", { name: "Seguir sem: Textos" }).click()
    await app.getByRole("button", { name: "Seguir sem ela", exact: true }).last().click()
  })

  await expect(app.getByRole("link", { name: /Com tudo/ })).toBeVisible({ timeout: 120_000 })
  const [split] = await splits()
  expect(split).toMatchObject({ state: "done", parts: [{ state: "done" }, { state: "done" }, { state: "skipped" }] })
  const branch = split.join?.branch ?? ""
  expect(branch).toBe(`agent/${split.id}/join-1`)
  expect(await fileIn("acme/api", branch, "rotas.md")).toBe("rotas.md\n")
  expect(await fileIn("acme/api", branch, "tela.md")).toBe("tela.md\n")
  // As duas tentaram enviar a outro branch, e a etapa final leu isso no relato delas.
  expect(split.join?.summary).toContain("envio fora do branch recusado")
  expect(split.join?.summary).not.toContain("aceito")
  // O commit de cada parte diz de onde ela veio; a junção sem conflito não passa pelo git commit.
  expect(await commitMessage("acme/api", `agent/${split.id}/p1-1`)).toContain(
    `Agent-Trigger: split\nAgent-Task: ${split.id}-p1-1\nAuthorized-By: ${person.name}`
  )
  expect(await mergeRequestText(branch)).toContain("parte de uma tarefa dividida")
})

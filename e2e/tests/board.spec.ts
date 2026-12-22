import { Board, SERVERS } from "../support/board.ts"
import { expect, test } from "../support/test.ts"

const STAGES = { working: "Fazendo", waiting: "Aguardando", review: "Em revisão" }

test.afterEach(({ person }) => Board.cleanUp(person))

test("no GitLab, a tarefa vai da fila à conclusão só pelo quadro", async ({ app, person }) => {
  test.setTimeout(300_000)
  const board = await Board.create(person, SERVERS.gitlab, "Sprint")
  const old = await board.issue("Já estava na fila", "Não comece sozinho.", { column: "Fila" })
  const iid = await board.issue("Total do carrinho", "O total ignora a moeda. [eco: perguntar Qual moeda?]")

  await test.step("o dono liga o quadro, e os cartões antigos ficam como estão", async () => {
    await app.getByRole("button", { name: "Configurações" }).click()
    await app.getByRole("button", { name: "Automação" }).click()
    await app.getByRole("button", { name: /^Acompanhar pelo quadro/ }).click()
    const dialog = app.getByRole("dialog", { name: "Acompanhar pelo quadro" })
    await expect(dialog.getByRole("combobox", { name: "Fila" })).toContainText("Fila")
    await expect(dialog.getByRole("combobox", { name: "Esperando resposta" })).toContainText("Aguardando")
    // "Pronto" é só uma label: concluir, aqui, é fechar a issue.
    await dialog.getByRole("combobox", { name: "Concluída" }).click()
    await app.getByRole("option", { name: "Closed" }).click()
    await dialog.getByRole("button", { name: "Conferir" }).click()
    await expect(dialog.getByRole("checkbox", { name: "Começar também o 1 cartão que já está em Fila" })).not.toBeChecked()
    await dialog.getByRole("button", { name: "Acompanhar este quadro" }).click()
    await expect(app.getByRole("button", { name: /^Acompanha o quadro Sprint/ })).toBeVisible()
  })

  await test.step("quem não comanda o agente não o aciona", async () => {
    const other = await board.issue("De outra pessoa", "Faça isto.", { by: "bia" })
    await board.drag(other, "Fila", "bia")
    await board.settled()
    expect(await board.tasks(other)).toHaveLength(0)
  })

  const path = ["Open", "Fila", "Fazendo", "Aguardando"]
  await test.step("na fila, o agente começa e pergunta na issue", async () => {
    await board.drag(iid, "Fila")
    await board.expectPath(iid, path, 120_000)
    expect((await board.see(iid)).notes.map((n) => n.body).join("\n")).toContain("Qual moeda?")
    const row = app.getByRole("row", { name: /Total do carrinho/ })
    await expect(row.getByRole("link", { name: "Esperando resposta no quadro Sprint" })).toBeVisible()
  })

  await test.step("a resposta retoma o trabalho, e o MR leva à revisão", async () => {
    await board.comment(iid, `Real. [eco: publicar agent/issue-${iid}]`)
    path.push("Fazendo", "Em revisão")
    await board.expectPath(iid, path)
  })

  const { changes } = await board.see(iid)
  expect(changes).toHaveLength(1)
  await test.step("um comentário no MR faz mais uma rodada", async () => {
    await board.comment(changes[0].iid, "Falta o teste. [eco: responder Teste incluído]")
    path.push("Fazendo", "Em revisão")
    await board.expectPath(iid, path)
  })

  await test.step("o merge conclui, e um evento repetido não muda nada", async () => {
    await board.merge(changes[0].iid)
    path.push("Closed")
    await board.expectPath(iid, path)
    await board.settled()
    await board.repeatLastEvent()
    await board.settled()
    await board.expectPath(iid, path)
    expect(await board.tasks(iid)).toMatchObject([{ state: "done" }])
  })

  await test.step("arrastar de volta retoma, e concluir à mão encerra", async () => {
    await board.drag(iid, "Fila")
    path.push("Fila", "Fazendo")
    await board.expectPath(iid, path)
    await expect.poll(async () => (await board.tasks(iid))[0].state).toBe("running")
    await board.drag(iid, "Closed")
    path.push("Closed")
    await expect.poll(async () => (await board.tasks(iid))[0].state).toBe("done")
    await board.settled()
    await board.expectPath(iid, path)
  })

  expect(await board.tasks(iid)).toHaveLength(1)
  expect(await board.tasks(old)).toHaveLength(0)
  await board.expectPath(old, ["Fila"])
})

test("no GitHub, a consulta ao projeto dá o mesmo resultado", async ({ person }) => {
  // O GitHub não avisa dos movimentos: cada um espera a consulta seguinte.
  test.setTimeout(420_000)
  const byPoll = 150_000
  const board = await Board.create(person, SERVERS.github, "Entregas")
  const old = await board.issue("Já estava na fila", "Não comece sozinho.", { column: "Fila" })
  const iid = await board.issue("Total do carrinho", "O total ignora a moeda. [eco: perguntar Qual moeda?]", { column: "Ideias" })
  const { results } = await person.api.send<{ results: { id: string; suggested: Record<string, string> }[] }>(
    "GET",
    `/api/v1/triggers/${board.triggerId}/boards`
  )
  const request = { boardId: board.id, stages: results.find((b) => b.id === board.id)?.suggested }
  expect(request.stages).toEqual({ queue: "op-Fila", ...Object.fromEntries(Object.entries(STAGES).map(([k, v]) => [k, `op-${v}`])), done: "op-Pronto" })
  expect(await person.api.send("POST", `/api/v1/triggers/${board.triggerId}/flow/check`, request)).toMatchObject({
    problems: [],
    queued: 1,
    polled: true,
  })
  await person.api.send("PUT", `/api/v1/triggers/${board.triggerId}/flow`, request)

  const other = await board.issue("De outra pessoa", "Faça isto.", { by: "bia", column: "Ideias" })
  await board.drag(other, "Fila", "bia")
  await board.drag(iid, "Fila")
  const path = ["Ideias", "Fila", "Fazendo", "Aguardando"]
  await board.expectPath(iid, path, byPoll)
  expect((await board.see(iid)).notes.map((n) => n.body).join("\n")).toContain("Qual moeda?")
  expect(await board.tasks(other)).toHaveLength(0) // foi vista na mesma consulta

  await board.comment(iid, `Real. [eco: publicar agent/issue-${iid}]`)
  path.push("Fazendo", "Em revisão")
  await board.expectPath(iid, path)
  const [change] = (await board.see(iid)).changes
  await board.comment(change.iid, "Falta o teste. [eco: responder Teste incluído]")
  path.push("Fazendo", "Em revisão")
  await board.expectPath(iid, path)
  await board.merge(change.iid)
  path.push("Pronto")
  await board.expectPath(iid, path)
  expect(await board.tasks(iid)).toMatchObject([{ state: "done", board: { stage: "done", board: "Entregas" } }])

  // O merge fechou a issue, que no GitHub continua fechada ao voltar para a fila.
  expect((await board.see(iid)).state).toBe("closed")
  await board.drag(iid, "Fila")
  path.push("Fila", "Fazendo")
  await board.expectPath(iid, path, byPoll)
  await board.drag(iid, "Pronto")
  path.push("Pronto")
  await expect.poll(async () => (await board.tasks(iid))[0].state, { timeout: byPoll }).toBe("done")
  await board.expectPath(iid, path)

  expect(await board.tasks(iid)).toHaveLength(1)
  expect(await board.tasks(old)).toHaveLength(0)
  await board.expectPath(old, ["Fila"])
})

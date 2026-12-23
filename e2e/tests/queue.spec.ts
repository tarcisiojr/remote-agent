import { Board, SERVERS } from "../support/board.ts"
import { expect, test } from "../support/test.ts"

test.afterEach(({ person }) => Board.cleanUp(person))

test("quem espera uma vaga pode sair da fila, e a plataforma confere a issue antes de começar", async ({ app, admin, person }) => {
  test.setTimeout(240_000)
  // O limite é só do time deste cenário, e a sandbox dele ocupa a única vaga.
  const team = await admin.send<{ id: string }>("POST", "/api/v1/teams", { name: `Fila ${person.email.slice(4, 12)}` })
  await admin.send("POST", `/api/v1/teams/${team.id}/members`, { email: person.email, role: "member" })
  await admin.send("PUT", `/api/v1/teams/${team.id}/budget`, { running: 1 })
  const busy = await person.createSandbox({ title: "Ocupa a vaga", teamId: team.id })
  const board = await Board.create(person, SERVERS.queue, "Fila", team.id)
  const labeled = { column: "agent" }
  const closed = await board.issue("Botão desalinhado", "Alinhe o botão.", labeled)
  const canceled = await board.issue("Trocar a biblioteca de datas", "Use a nova.", labeled)
  const kept = await board.issue("Total do carrinho", "O total ignora a moeda.", labeled)
  await board.settled()

  /** O que a plataforma disse na issue ao tirar a tarefa da fila. */
  const farewells = async (iid: number) => (await board.see(iid)).notes.map((n) => n.body).filter((text) => text.includes("saiu da fila sem começar"))

  await app.reload() // ela entrou no time com a página já aberta
  await app.getByRole("button", { name: "Configurações" }).click()
  await app.getByRole("button", { name: "Automação" }).click()
  const queue = app.getByRole("region", { name: "Fila de acme/apps/fila" })
  const waiting = queue.getByRole("listitem")

  await test.step("a fila mostra as três na ordem de chegada e por que esperam", async () => {
    await expect(waiting).toHaveCount(3)
    for (const [i, title] of ["Botão desalinhado", "Trocar a biblioteca de datas", "Total do carrinho"].entries()) {
      await expect(waiting.nth(i)).toContainText(title)
      await expect(waiting.nth(i)).toContainText(`${i + 1}ª do gatilho`)
      await expect(waiting.nth(i)).toContainText("Esperando", { ignoreCase: true })
    }
  })

  await test.step("a pessoa troca o prazo de espera do gatilho", async () => {
    await app.getByRole("button", { name: /^Espera na fila até 35 dias/ }).click()
    await app.getByRole("spinbutton", { name: "Dias na fila" }).fill("10")
    await app.getByRole("button", { name: "Salvar" }).click()
    await expect(app.getByRole("button", { name: /^Espera na fila até 10 dias/ })).toBeVisible()
  })

  await test.step("a que ela tira não começa, e a issue recebe uma resposta", async () => {
    await queue.getByRole("button", { name: `Tirar #${canceled} Trocar a biblioteca de datas da fila` }).click()
    await app.getByRole("alertdialog").getByRole("button", { name: "Tirar da fila" }).click()
    await expect(waiting).toHaveCount(2)
    await expect.poll(() => farewells(canceled)).toHaveLength(1)
  })

  await test.step("com a vaga aberta, a issue fechada sai e a outra começa", async () => {
    await board.drag(closed, "Closed")
    await board.settled()
    await person.api.send("POST", `/api/v1/sandboxes/${busy.id}/suspend`)
    await expect.poll(async () => (await board.tasks(kept))[0].state, { timeout: 90_000 }).toBe("running")
    await expect(queue).toBeHidden()
    expect(await board.tasks(closed)).toMatchObject([{ state: "canceled", detail: "a issue foi fechada enquanto a tarefa esperava" }])
    await expect.poll(() => farewells(closed)).toHaveLength(1)
  })

  await test.step("nenhuma começou duas vezes nem repetiu a resposta", async () => {
    await board.repeatLastEvent()
    await board.settled()
    expect(await board.tasks(canceled)).toMatchObject([{ state: "canceled" }])
    expect((await board.tasks(canceled))[0].sandboxId ?? "").toBe("")
    expect(await board.tasks(kept)).toHaveLength(1)
    expect([await farewells(closed), await farewells(canceled), await farewells(kept)].map((l) => l.length)).toEqual([1, 1, 0])
    const { results } = await person.api.send<{ results: unknown[] }>("GET", "/api/v1/sandboxes")
    expect(results).toHaveLength(2)
  })
})

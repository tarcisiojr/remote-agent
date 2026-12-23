import { ReviewedRepo } from "../support/review.ts"
import { expect, test } from "../support/test.ts"

const FIRST = "def total(itens):\n    soma = 0  # DEFEITO ignora a moeda\n    return soma + 1  # DEFEITO soma um a mais\n"
const FIXED = "def total(itens):\n    # Só em reais.\n    soma = 0  # DEFEITO ignora a moeda\n    return soma\n"

test("no GitLab, o revisor comenta na linha, sem publicar código, e atualiza a cada push", async ({ app, person }) => {
  test.setTimeout(300_000)
  const repo = await ReviewedRepo.create(person, "gitlab")
  const before = await repo.open("Aberto antes de ligar", FIRST)
  expect(await repo.review(before)).toBeUndefined()

  await test.step("o dono liga o revisor no gatilho", async () => {
    await app.getByRole("button", { name: "Configurações" }).click()
    await app.getByRole("button", { name: "Automação" }).click()
    await app.getByRole("button", { name: /^Não revisa MRs e PRs/ }).click()
    await app.getByRole("combobox", { name: "Revisar MRs e PRs" }).click()
    await app.getByRole("option", { name: "Também a cada push" }).click()
    await app.getByRole("button", { name: "Salvar", exact: true }).click()
    await expect(app.getByRole("button", { name: /^Revisa MRs e PRs a cada push/ })).toBeVisible()
  })

  const title = "Somar o carrinho"
  const iid = await repo.open(title, FIRST, { draft: true })
  await test.step("o rascunho espera, e ao sair dele a revisão chega", async () => {
    expect(await repo.review(iid)).toBeUndefined()
    await repo.ready(iid)
    const { notes, lines, others } = await repo.reviewed(iid)
    expect(lines.map((l) => [l.line, l.resolved])).toEqual([
      [2, false],
      [3, false],
    ])
    expect(lines[0].body).toContain("Gravidade: alta")
    expect(lines[0].body).toContain("ignora a moeda")
    // O que o agente escreveu é só texto: nem ação rápida nem aviso em massa.
    for (const { body } of lines) expect(body).not.toMatch(/^\/close|(^|\s)@all/m)
    expect(notes).toHaveLength(1)
    // A sandbox só lê, e o agente só tem as duas ferramentas.
    expect(notes[0].body).toContain("envio recusado, mudança lida pelo git, ferramentas read_change submit_review.")
    expect(notes[0].body).toContain("não aprova a mudança nem impede o merge")
    expect(others).toEqual([])
  })

  await test.step("o push novo atualiza os comentários em vez de repetir", async () => {
    const old = await repo.see(iid)
    await repo.push(iid, FIXED)
    const now = await repo.reviewed(iid)
    expect(now.lines.map((l) => l.id)).toEqual(old.lines.map((l) => l.id))
    expect(now.lines.map((l) => l.resolved)).toEqual([false, true])
    expect(now.lines[1].body).toContain("Não se aplica mais")
    expect(now.notes).toHaveLength(1)
    expect(now.notes[0].body).toContain(now.head.slice(0, 8))
  })

  await test.step("a mesma versão não é revisada de novo, nem a pedido", async () => {
    const { notes, lines } = await repo.see(iid)
    await repo.comment(iid, "/agent revisar")
    await repo.reviewed(iid)
    const now = await repo.see(iid)
    expect(now.lines).toEqual(lines)
    expect(now.notes).toHaveLength(notes.length + 1)
  })

  await test.step("a tela conta como foi, e a sandbox do revisor não fica", async () => {
    await app.getByRole("button", { name: /^Revisa MRs e PRs a cada push/ }).click()
    const reviews = app.getByRole("region", { name: "Últimas revisões" })
    await expect(reviews.getByRole("link", { name: title })).toBeVisible()
    // Só o que continua valendo.
    await expect(reviews.getByText("publicada, 1 comentário")).toBeVisible()
    const { results } = await person.api.send<{ results: unknown[] }>("GET", "/api/v1/sandboxes")
    expect(results).toEqual([])
  })
})

test("no GitHub, um fork só é revisado a pedido de quem administra o repositório", async ({ person }) => {
  test.setTimeout(300_000)
  const repo = await ReviewedRepo.create(person, "github", { review: { everyPush: false }, allowedUsers: ["bia"] })
  const fork = await repo.open("Contribuição de fora", FIRST, { fork: true })

  await test.step("nem ao abrir, nem a pedido de quem só escreve no repositório", async () => {
    expect(await repo.review(fork)).toBeUndefined()
    await repo.comment(fork, "/agent revisar", "bia")
    await expect.poll(async () => (await repo.review(fork))?.detail).toContain("bia não administra")
    const { lines, notes } = await repo.see(fork)
    expect(lines).toEqual([])
    expect(notes).toHaveLength(1) // só o pedido
  })

  await test.step("quem administra pede, e a revisão sai", async () => {
    await repo.comment(fork, "/agent revisar")
    await expect.poll(async () => (await repo.review(fork))?.state).not.toBe("failed")
    const { lines, notes, others } = await repo.reviewed(fork)
    expect(lines.map((l) => l.line)).toEqual([2, 3])
    expect(notes.at(-1)?.body).toContain("envio recusado, mudança lida pelo git")
    expect(others).toEqual([])
  })

  await test.step("sem a opção, o push não gera outra revisão", async () => {
    const { head } = await repo.see(fork)
    await repo.push(fork, FIXED)
    expect((await repo.review(fork))?.commit).toBe(head)
  })

  await test.step("se conversas abertas travam o merge, tudo vai no resumo", async () => {
    await repo.requireResolvedThreads()
    const iid = await repo.open("Somar o carrinho", FIRST)
    const { lines, notes, others } = await repo.reviewed(iid)
    expect(lines).toEqual([])
    expect(notes).toHaveLength(1)
    expect(notes[0].body).toContain("total.py")
    expect(notes[0].body).toContain("linha 3")
    expect(others).toEqual([])
  })

  await test.step("e as conversas abertas antes disso são resolvidas na revisão seguinte", async () => {
    await repo.comment(fork, "/agent revisar")
    const { lines, notes, others } = await repo.reviewed(fork)
    expect(lines.map((l) => l.resolved)).toEqual([true, true])
    expect(notes.some((n) => n.body.includes("ignora a moeda"))).toBe(true)
    expect(others).toEqual([])
  })

  await test.step("um PR fechado no meio da revisão não recebe nada", async () => {
    const iid = await repo.open("Desistir da soma", FIRST)
    await expect.poll(async () => (await repo.review(iid))?.state, { timeout: 60_000 }).toBe("running")
    await repo.close(iid)
    await expect.poll(async () => (await repo.review(iid))?.detail).toContain("fechada ou mesclada")
    const { lines, notes } = await repo.see(iid)
    expect([...lines, ...notes]).toEqual([])
  })
})

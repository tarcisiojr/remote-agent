import { docker, sandboxResources } from "../../support/docker.ts"
import { expect, test } from "../../support/test.ts"
import { expectConnected, openSession, sandboxAction, sandboxHeading, TerminalPage } from "../../support/ui.ts"

const ECO = { agent: "Eco", prompt: "eco>" }
const CLAUDE = { agent: "Claude Code", prompt: "claude>" }

// A plataforma confere as que estão sem conexão há 2 min, duas vezes seguidas.
const NOTICED = 270_000

/** Remove o container da sandbox por fora, como uma limpeza do Docker faria. */
async function removeContainer(id: string) {
  const { containers } = await sandboxResources(id)
  expect(containers).toHaveLength(1)
  await docker("rm", "-f", ...containers)
}

/** O volume do workspace, pelo nome: o que o Docker cria sozinho não tem rótulos. */
async function workspaceVolume(id: string): Promise<string> {
  return (await docker("volume", "ls", "-q", "--filter", `name=ra-ws-${id}`)).trim()
}

/** Roda um comando no workspace da sandbox. */
async function inWorkspace(id: string, script: string): Promise<string> {
  const { containers } = await sandboxResources(id)
  return docker("exec", "-w", "/home/dev/workspace", containers[0], "sh", "-c", script)
}

// Um de cada vez, nesta ordem: o segundo desliga a suspensão por ociosidade que o
// primeiro espera.
test.describe.configure({ mode: "default" })

test.describe("com o Claude Code homologado", () => {
  test.beforeAll(({ admin }) => admin.send("PUT", "/api/v1/agents", { enabled: ["eco", "claude"], default: "eco" }))
  test.afterAll(({ admin }) => admin.send("PUT", "/api/v1/agents", { enabled: ["eco"], default: "eco" }))

  test("a ociosa é suspensa e volta à conversa; a que roda um comando silencioso continua", async ({ app, person }) => {
    // CP_IDLE_TIMEOUT são 2 min, e a plataforma confere a cada um.
    test.setTimeout(420_000)
    const working = await person.createSandbox({ title: "Compilando" })
    const idle = await person.createSandbox({ title: "Parada" })
    await expectConnected(app, "Compilando")
    await expectConnected(app, "Parada")

    // O comando começa antes: quando a outra for suspensa, esta está calada há mais tempo.
    const work = await openSession(app, "Compilando", "obra", ECO)
    // O que nasce junto com a sessão é tomado por servidor do agente, e não por comando.
    const age = async () => Date.now() - Date.parse((await person.api.sandbox(working.id)).sessions[0].createdAt)
    await expect.poll(age, { timeout: 30_000 }).toBeGreaterThan(8_000)
    await work.type("trabalhar 240")
    const conversation = await openSession(app, "Parada", "conversa", CLAUDE)
    await conversation.type("lembrar do número 42")
    await conversation.expectText("anotado")
    // Terminal aberto conta como uso.
    await app.getByRole("button", { name: "Visão geral" }).click()

    await expect.poll(async () => (await person.api.sandbox(idle.id)).state, { timeout: 240_000 }).toBe("suspended")
    expect(await person.api.sandbox(working.id)).toMatchObject({ state: "running", lifecycle: { awake: "busy" } })
    await app.getByRole("button", { name: "Ações de Compilando" }).click()
    await expect(app.getByText("Continua ligada enquanto o agente roda um comando.")).toBeVisible()
    await app.keyboard.press("Escape")

    await sandboxAction(app, "Parada", "Retomar")
    await expectConnected(app, "Parada")
    await app.getByRole("button", { name: /conversa/ }).first().click()
    await new TerminalPage(app).expectText("antes: lembrar do número 42")

    await app.getByRole("button", { name: /obra/ }).first().click()
    await expect.poll(() => new TerminalPage(app).text(), { timeout: 180_000 }).toContain("trabalho concluído")
  })

  test("a sandbox cujo container sumiu volta com os arquivos, e sem o workspace só pode ser apagada", async ({
    app,
    person,
  }) => {
    test.setTimeout(480_000)
    const model = await person.createSandbox({ title: "Modelo" })
    await inWorkspace(model.id, "echo original > nota.txt")
    const blueprint = await person.api.send<{ id: string }>("POST", `/api/v1/sandboxes/${model.id}/blueprints`, {
      name: "Com nota",
      description: "",
    })
    await person.api.send("POST", `/api/v1/sandboxes/${model.id}/suspend`)
    const kept = await person.createSandbox({ title: "Guardada", blueprint: blueprint.id })
    const gone = await person.createSandbox({ title: "Sem código" })
    await expectConnected(app, "Guardada")
    await expectConnected(app, "Sem código")
    const conversation = await openSession(app, "Guardada", "conversa", CLAUDE)
    await conversation.type("lembrar do número 42")
    await conversation.expectText("anotado")
    await app.getByRole("button", { name: "Visão geral" }).click()
    expect(await inWorkspace(kept.id, "cat nota.txt")).toBe("original\n")
    await inWorkspace(kept.id, "echo alterada > nota.txt")

    await removeContainer(kept.id)
    await removeContainer(gone.id)
    await docker("volume", "rm", await workspaceVolume(gone.id))

    const state = (id: string) => person.api.sandbox(id)
    await expect.poll(async () => (await state(kept.id)).loss, { timeout: NOTICED }).toBe("container")
    await expect.poll(async () => (await state(gone.id)).loss, { timeout: NOTICED }).toBe("workspace")

    await test.step("recupera pela interface, sabendo o que se perdeu", async () => {
      await expect(sandboxHeading(app, "Guardada")).toHaveText(/sem ambiente/)
      await app.getByRole("button", { name: "Retomar Guardada" }).click()
      const dialog = app.getByRole("alertdialog")
      await expect(dialog).toContainText("O que foi instalado fora do workspace")
      await dialog.getByRole("button", { name: "Recriar e retomar" }).click()
      await expectConnected(app, "Guardada")
      // O blueprint não é copiado de novo por cima do que a pessoa mudou.
      expect(await inWorkspace(kept.id, "cat nota.txt")).toBe("alterada\n")
      await expect(app.getByText("O ambiente foi recriado")).toBeVisible()
      await app.getByRole("button", { name: /conversa/ }).first().click()
      await new TerminalPage(app).expectText("antes: lembrar do número 42")
    })

    await test.step("a suspensa sem workspace não vira blueprint, nem ganha um volume vazio", async () => {
      await expect.poll(async () => (await state(model.id)).state, { timeout: 60_000 }).toBe("suspended")
      await removeContainer(model.id)
      await docker("volume", "rm", await workspaceVolume(model.id))
      const save = person.api.send("POST", `/api/v1/sandboxes/${model.id}/blueprints`, { name: "Vazio", description: "" })
      await expect(save).rejects.toThrow(/409/)
      expect(await workspaceVolume(model.id)).toBe("")
    })

    await test.step("sem o workspace, não recria nem cria o volume, e oferece apagar", async () => {
      await expect(sandboxHeading(app, "Sem código")).toHaveText(/perdida/)
      await expect(app.getByRole("button", { name: "Retomar Sem código" })).toHaveCount(0)
      await person.api.send("POST", `/api/v1/sandboxes/${gone.id}/resume`)
      await expect.poll(async () => (await state(gone.id)).state).toBe("failed")
      expect((await sandboxResources(gone.id)).containers).toEqual([])
      expect(await workspaceVolume(gone.id)).toBe("")

      await app.getByRole("button", { name: "Apagar Sem código" }).click()
      await app.getByRole("alertdialog").getByRole("button", { name: "Apagar sandbox" }).click()
      await expect(sandboxHeading(app, "Sem código")).toHaveCount(0)
      await expect.poll(() => sandboxResources(gone.id)).toEqual({ containers: [], volumes: [] })
    })
  })
})

test("no limite de ligadas, a pessoa suspende uma e segue, com o tamanho que escolheu", async ({
  app,
  person,
  newPerson,
  browser,
}) => {
  test.setTimeout(180_000)
  const boss = await newPerson("Bia", "admin")
  // Os 2 min do e2e são menos do que a interface aceita salvar.
  const { limits } = await boss.api.send<{ limits: object }>("GET", "/api/v1/limits")
  const before = { ...limits, idleSuspend: 0 }
  await boss.api.send("PUT", "/api/v1/limits", before)
  const context = await browser.newContext({ storageState: await boss.api.http.storageState(), locale: "pt-BR" })
  try {
    await test.step("quem administra vê o efeito antes de salvar", async () => {
      const page = await context.newPage()
      await page.goto("/")
      await page.getByRole("button", { name: "Configurações" }).click()
      const sections = page.getByRole("navigation", { name: "Seções das configurações" })
      await sections.getByRole("button", { name: "Tempos e limites" }).click()
      await expect(page.getByText(/^Agora: \d+ ligadas?/)).toBeVisible()
      await page.getByLabel("Ligadas ao mesmo tempo, por pessoa").fill("2")
      await expect(page.getByText("Salvar não muda nenhuma sandbox que existe hoje.")).toBeVisible()
      await page.getByRole("button", { name: "Adicionar tamanho" }).click()
      await page.getByLabel("Nome do tamanho 1").fill("Compacto")
      await page.getByRole("combobox", { name: "CPUs de Compacto" }).click()
      await page.getByRole("option", { name: "1 CPU", exact: true }).click()
      await page.getByRole("button", { name: "Salvar" }).click()
      await expect(page.getByText("Tempos e limites salvos")).toBeVisible()
    })

    await person.createSandbox({ title: "Primeira" })
    await person.createSandbox({ title: "Segunda" })
    await expectConnected(app, "Primeira")
    await expectConnected(app, "Segunda")

    await app.getByRole("button", { name: "Nova sandbox" }).click()
    await app.getByLabel("Do que se trata").fill("Terceira")
    await app.getByRole("combobox", { name: "Tamanho" }).click()
    await app.getByRole("option", { name: /^Compacto/ }).click()
    await app.getByRole("button", { name: "Criar sandbox" }).click()
    await expect(app.getByText("Você está no limite de sandboxes ligadas")).toBeVisible()
    await app.getByRole("button", { name: "Suspender Primeira e continuar" }).click()
    await expectConnected(app, "Terceira")
    await expect(sandboxHeading(app, "Primeira")).toHaveText(/suspensa/, { timeout: 60_000 })

    const { results } = await person.api.send<{ results: { id: string; title: string }[] }>("GET", "/api/v1/sandboxes")
    const third = results.find((s) => s.title === "Terceira")
    const container = (await docker("ps", "-q", "--filter", `label=remote-agents.sandbox=${third?.id}`)).trim()
    const [quota, period] = (await docker("inspect", "-f", "{{.HostConfig.CpuQuota}} {{.HostConfig.CpuPeriod}}", container)).split(" ")
    expect(Number(quota) / Number(period), "processadores da sandbox").toBe(1)

    await test.step("fixar a tira da limpeza", async () => {
      await sandboxAction(app, "Primeira", "Fixar para não ser apagada")
      await app.getByRole("button", { name: "Ações de Primeira" }).click()
      await expect(app.getByText("Fixada: a limpeza não a apaga.")).toBeVisible()
    })
  } finally {
    await boss.api.send("PUT", "/api/v1/limits", before)
    await context.close()
  }
})

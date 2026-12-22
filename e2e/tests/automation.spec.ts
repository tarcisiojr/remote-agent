import { Api } from "../support/api.ts"
import { docker, sandboxResources } from "../support/docker.ts"
import { REPO_URL } from "../support/platform.ts"
import { commitMessage, receivedByScm } from "../support/scm.ts"
import { expect, test } from "../support/test.ts"
import { openSession, TerminalPage } from "../support/ui.ts"

interface Trigger {
  webhookUrl: string
  secret: string
}

interface Task {
  sandboxId: string
  session: string
  title: string
}

const issue = {
  object_kind: "issue",
  project: { path_with_namespace: "acme/api" },
  user: { id: 7, username: "ana" },
  object_attributes: {
    iid: 12,
    author_id: 7,
    title: "Corrigir o total do carrinho",
    description: "O total ignora o desconto.",
    url: "https://git.example.com/acme/api/-/issues/12",
    action: "open",
  },
  labels: [{ title: "agent" }],
}

/** A descrição do MR que a plataforma abriu para o branch. */
async function mergeRequestText(branch: string) {
  const mr = (await receivedByScm()).find((r) => r.path.endsWith("/merge_requests") && r.body.source_branch === branch)
  return mr?.body.description
}

test("a issue com a label abre uma tarefa com o repositório clonado", async ({ app, person }) => {
  test.setTimeout(300_000)
  await person.api.send("POST", "/api/v1/connections", {
    provider: "gitlab",
    token: "token-ana",
    repositories: { all: true, only: [] },
  })
  const trigger = await person.api.send<Trigger>("POST", "/api/v1/triggers", {
    repoUrl: REPO_URL,
    label: "agent",
    blueprint: "linux-claude",
  })

  // Quem chama é o servidor de código: sem sessão, só com o segredo.
  const outside = await Api.anonymous()
  const send = (token: string) =>
    outside.http.post(trigger.webhookUrl, {
      headers: { "X-Gitlab-Token": token },
      data: issue,
    })
  expect((await send("segredo-errado")).status()).toBe(401)
  const accepted = await send(trigger.secret)
  expect(accepted.ok(), await accepted.text()).toBe(true)
  await outside.close()

  await app.getByRole("button", { name: "Configurações" }).click()
  await app.getByRole("button", { name: "Automação" }).click()
  const task = app.getByRole("row", { name: /Corrigir o total do carrinho/ })
  await expect(task).toHaveCount(1)
  await task.getByRole("button", { name: "Acompanhar" }).click({ timeout: 60_000 })

  const terminal = new TerminalPage(app)
  await terminal.expectText("O total ignora o desconto.")
  await terminal.type("ler LEIAME.md")
  await terminal.expectText("conteúdo: repositório da acme")

  await expect
    .poll(async () => (await receivedByScm()).map((r) => r.path))
    .toContain("/projects/acme/api/issues/12/notes")

  // O que o agente publica sozinho diz o que o acionou e quem autorizou.
  await terminal.type("publicar agent/carrinho")
  await terminal.expectText("publicado")
  const message = await commitMessage("acme/api", "agent/carrinho")
  expect(message).toMatch(
    new RegExp(
      `^fix: corrigir o total\n\nAgent: Eco\nAgent-Mode: autonomous\nAgent-Trigger: issue\nAgent-Task: tsk-\\w+\nAuthorized-By: ${person.name}$`
    )
  )
  expect(await mergeRequestText("agent/carrinho")).toContain(
    `Agente: Eco (autônomo), acionado por uma issue, autorizado por ${person.name}.`
  )
  const writes = (await receivedByScm()).filter((r) => r.path === "/projects/acme/api/issues/12/notes")
  expect(writes[0].body.body).toContain("Agente: Eco (autônomo)")

  await test.step("na sandbox recriada, a sessão da tarefa mantém a marca", async () => {
    const tasks = await person.api.send<{ results: Task[] }>("GET", "/api/v1/tasks")
    const task = tasks.results[0]
    const { sandboxId } = task
    const state = async () => (await person.api.sandbox(sandboxId)).state
    await person.api.send("POST", `/api/v1/sandboxes/${sandboxId}/suspend`)
    await expect.poll(state, { timeout: 60_000 }).toBe("suspended")
    const before = (await sandboxResources(sandboxId)).containers
    await docker("rm", "-f", ...before)
    await person.api.send("POST", `/api/v1/sandboxes/${sandboxId}/resume`)
    await expect.poll(state, { timeout: 90_000 }).toBe("running")
    expect((await sandboxResources(sandboxId)).containers).not.toEqual(before)

    // O eco não retoma conversas, então a pessoa abre outra sessão, e o servidor
    // continua sabendo que a sandbox é de uma tarefa.
    await app.reload()
    const mine = await openSession(app, task.title, "minha")
    await mine.type("publicar agent/recriada")
    await mine.expectText("publicado")
    expect(await commitMessage("acme/api", "agent/recriada")).toContain("Agent-Mode: assisted")
    expect(await mergeRequestText("agent/recriada")).toContain(
      "Agente: Eco (assistido), em sessão aberta pela pessoa, na sandbox de uma tarefa autônoma."
    )

    // A sessão da tarefa, quando o agente sabe retomá-la, usa a marca do volume.
    const commit = `
      eval "$(cat /proc/[0-9]*/environ 2>/dev/null | tr '\\0' '\\n' | grep -aE '^AGENTD_GIT_(BIN|MARKS)=' | sort -u)"
      export AGENTD_GIT_MARKS AGENTD_SESSION=${task.session}
      "$AGENTD_GIT_BIN/git" commit -q --allow-empty -m "fix: corrigir o total" && git log -1 --format=%B`
    const [container] = (await sandboxResources(sandboxId)).containers
    const again = await docker("exec", "-w", "/home/dev/workspace", container, "sh", "-c", commit)
    expect(again.trim()).toBe(message)
  })
})

test("na sessão que a pessoa abriu, o commit e o MR dizem que ela participou", async ({ app, person }) => {
  await person.api.send("POST", "/api/v1/connections", {
    provider: "gitlab",
    token: "token-ana",
    repositories: { all: true, only: [] },
  })
  await person.createSandbox({ title: "Total do carrinho", repoUrl: REPO_URL })
  const terminal = await openSession(app, "Total do carrinho", "minha")
  await terminal.type("publicar agent/assistido")
  await terminal.expectText("publicado")
  expect(await commitMessage("acme/api", "agent/assistido")).toBe(
    "fix: corrigir o total\n\nAgent: Eco\nAgent-Mode: assisted"
  )
  expect(await mergeRequestText("agent/assistido")).toContain("Agente: Eco (assistido), em sessão aberta pela pessoa.")
})

test("a cópia de um agendamento nasce pausada, e o original continua ligado", async ({ app, person }) => {
  await person.api.send("POST", "/api/v1/schedules", {
    name: "Dependências",
    repoUrl: "",
    blueprint: "auto",
    agent: "",
    permissionMode: "default",
    instructions: "Atualize as dependências",
    cron: "0 9 1 1 *",
    timeZone: "UTC",
    paused: false,
    teamId: "",
  })
  await app.getByRole("button", { name: "Configurações" }).click()
  await app.getByRole("button", { name: "Automação" }).click()
  const menu = app.getByRole("button", { name: "Mais ações de Dependências", exact: true })
  const duplicate = async () => {
    await menu.click()
    await app.getByRole("menuitem", { name: "Duplicar" }).click()
  }

  await duplicate()
  const form = app.getByRole("form", { name: "Duplicar Dependências" })
  await expect(form.getByLabel("Nome")).toBeFocused()
  await app.keyboard.press("Escape")
  await expect(form).toHaveCount(0)
  await expect(menu).toBeFocused()

  await duplicate()
  await expect(form.getByLabel("Nome")).toHaveValue("Dependências (cópia)")
  await form.getByRole("button", { name: "Criar pausada" }).click()
  await expect(app.getByRole("switch", { name: "Tarefa Dependências (cópia) ativa" })).not.toBeChecked()
  await expect(app.getByRole("switch", { name: "Tarefa Dependências ativa" })).toBeChecked()

  const { results } = await person.api.send<{ results: Record<string, unknown>[] }>("GET", "/api/v1/schedules")
  const copy = results.find((s) => s.name === "Dependências (cópia)")
  expect(copy).toMatchObject({ paused: true, cron: "0 9 1 1 *", instructions: "Atualize as dependências" })
})

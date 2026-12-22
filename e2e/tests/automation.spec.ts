import { Api } from "../support/api.ts"
import { REPO_URL } from "../support/platform.ts"
import { receivedByScm } from "../support/scm.ts"
import { expect, test } from "../support/test.ts"
import { TerminalPage } from "../support/ui.ts"

interface Trigger {
  webhookUrl: string
  secret: string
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

test("a issue com a label abre uma tarefa com o repositório clonado", async ({ app, person }) => {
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
    outside.http.post(trigger.webhookUrl, { headers: { "X-Gitlab-Token": token }, data: issue })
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
})

import { sandboxResources } from "../support/docker.ts"
import { expect, test } from "../support/test.ts"
import { createSandbox, expectConnected, openSession, sandboxAction, sandboxHeading, TerminalPage } from "../support/ui.ts"

test("cria a sandbox, conversa no terminal e a sessão sobrevive a recarregar", async ({ app }) => {
  await createSandbox(app, "Corrigir o login")
  const terminal = await openSession(app, "Corrigir o login", "conversa")
  await terminal.type("bom dia")
  await terminal.expectText("eco: bom dia")

  await app.reload()
  // O endereço guarda a sessão em foco: ela reabre com o que já estava na tela.
  const reopened = new TerminalPage(app)
  await reopened.expectText("eco: bom dia")
  await reopened.type("ainda aqui")
  await reopened.expectText("eco: ainda aqui")
})

test("suspende, retoma e o workspace continua", async ({ app }) => {
  await createSandbox(app, "Pausa")
  const terminal = await openSession(app, "Pausa", "antes")
  await terminal.type("guardar anotação 42")
  await terminal.expectText("guardado: anotação 42")

  await sandboxAction(app, "Pausa", "Suspender")
  await expect(sandboxHeading(app, "Pausa")).toHaveText(/suspensa$/, { timeout: 60_000 })
  await expect(app.getByRole("button", { name: "Nova sessão em Pausa" })).toHaveCount(0)

  await sandboxAction(app, "Pausa", "Retomar")
  await expectConnected(app, "Pausa")
  const resumed = await openSession(app, "Pausa", "depois")
  await resumed.type("ler guardado.txt")
  await resumed.expectText("conteúdo: anotação 42")
})

test("apaga a sandbox depois de confirmar", async ({ app, person }) => {
  const sandbox = await person.createSandbox({ title: "Descartável" })
  await expectConnected(app, "Descartável")
  const before = await sandboxResources(sandbox.id)
  expect(before.containers).toHaveLength(1)
  expect(before.volumes).not.toHaveLength(0)

  await sandboxAction(app, "Descartável", "Apagar sandbox")
  const dialog = app.getByRole("alertdialog", { name: "Apagar Descartável?" })
  await dialog.getByRole("button", { name: "Cancelar" }).click()
  await expect(sandboxHeading(app, "Descartável")).toBeVisible()

  await sandboxAction(app, "Descartável", "Apagar sandbox")
  await dialog.getByRole("button", { name: "Apagar sandbox" }).click()
  await expect(sandboxHeading(app, "Descartável")).toHaveCount(0, { timeout: 60_000 })
  expect((await person.api.fetch("GET", `/api/v1/sandboxes/${sandbox.id}`)).status()).toBe(404)
  await expect.poll(() => sandboxResources(sandbox.id)).toEqual({ containers: [], volumes: [] })
})

test("anexa um arquivo, que chega inteiro à sandbox", async ({ app, person }) => {
  await person.createSandbox({ title: "Anexos" })
  await expectConnected(app, "Anexos")
  const terminal = await openSession(app, "Anexos", "arquivos")

  await app.keyboard.type("ler ")
  await app.locator('input[type="file"]').setInputFiles({
    name: "notas.txt",
    mimeType: "text/plain",
    buffer: Buffer.from("texto do anexo"),
  })
  await expect(app.getByText("notas.txt anexado")).toBeVisible()
  await terminal.expectText("notas.txt")
  await app.keyboard.press("Enter")
  await terminal.expectText("conteúdo: texto do anexo")
})

test("a sandbox só alcança os destinos liberados", async ({ app, person }) => {
  await person.createSandbox({ title: "Rede" })
  await expectConnected(app, "Rede")
  const terminal = await openSession(app, "Rede", "saida")

  // O liberado responde: a recusa seguinte não é falta de rede.
  await terminal.type("acessar https://git.example.com/healthz")
  await terminal.expectText("proxy 200, destino 200")
  await terminal.type("acessar https://proibido.example.com/")
  await terminal.expectText("proxy 403, destino 000")
})

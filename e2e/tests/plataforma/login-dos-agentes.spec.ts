import { containerOf } from "../../support/access.ts"
import { docker } from "../../support/docker.ts"
import { expect, test } from "../../support/test.ts"
import { expectConnected, openSection, sandboxAction } from "../../support/ui.ts"

const account = (n: number) => `${n}0000000-0000-4000-8000-000000000000`

/** Troca o login guardado de dentro da sandbox, como um agente poderia fazer. */
async function writeLogin(id: string, organization: string) {
  const login = JSON.stringify({ claudeAiOauth: { accessToken: "token-de-mentira", organizationUuid: organization } })
  await docker("exec", await containerOf(id), "sh", "-c", 'mkdir -p "$CLAUDE_SECURESTORAGE_CONFIG_DIR" && printf %s "$1" > "$CLAUDE_SECURESTORAGE_CONFIG_DIR/.credentials.json"', "sh", login)
}

test("o login que mudou de conta não chega a outra sandbox antes de a pessoa responder", async ({ app, person }) => {
  test.setTimeout(240_000)
  const first = await person.createSandbox({ title: "Primeira" })
  await writeLogin(first.id, account(1))
  const second = await person.createSandbox({ title: "Segunda" })
  const question = app.getByText("O login do Claude Code mudou de conta. Foi você?")

  await test.step("a primeira conta é registrada sem perguntar", async () => {
    await openSection(app, "Login dos agentes")
    await expect(app.getByText("Conta conhecida.")).toBeVisible()
    await expect(app.getByText(account(1))).toBeVisible()
  })

  const refused = async (title: string) => {
    const { id } = await person.api.send<{ id: string }>("POST", "/api/v1/sandboxes", { title, blueprint: "linux-claude" })
    await expect.poll(async () => (await person.api.sandbox(id)).state, { timeout: 60_000 }).toBe("failed")
    return id
  }

  await test.step("uma sandbox troca a conta, e a próxima não liga", async () => {
    await writeLogin(second.id, account(2))
    await refused("Terceira")
    await app.reload()
    await expect(question).toBeVisible()
    await app.getByRole("button", { name: "Conferir", exact: true }).click()
    await expect(app.getByText(account(1))).toBeVisible()
    await expect(app.getByText(account(2))).toBeVisible()
  })

  await test.step("confirmada, a conta nova passa a valer", async () => {
    await app.getByRole("button", { name: "Fui eu: usar esta conta" }).click()
    await expect(app.getByText("Conta conhecida.")).toBeVisible()
    await person.createSandbox({ title: "Quarta" })
  })

  await test.step("recusada, o login é apagado, e a sandbox liga sem ele", async () => {
    await writeLogin(second.id, account(3))
    await sandboxAction(app, "Primeira", "Suspender")
    await expect.poll(async () => (await person.api.sandbox(first.id)).state, { timeout: 60_000 }).toBe("suspended")
    await sandboxAction(app, "Primeira", "Retomar")
    await expect(app.getByRole("button", { name: "Não fui eu: apagar o login" })).toBeVisible()
    await app.getByRole("button", { name: "Não fui eu: apagar o login" }).click()
    await app.getByRole("button", { name: "Apagar o login", exact: true }).click()
    await expect(app.getByRole("button", { name: "Fui eu: usar esta conta" })).toBeHidden()
    const { state } = await person.api.sandbox(first.id)
    expect(state).toBe("suspended")
    await sandboxAction(app, "Primeira", "Retomar")
    await expectConnected(app, "Primeira")
    const files = await docker("exec", await containerOf(first.id), "sh", "-c", 'ls -A "$CLAUDE_SECURESTORAGE_CONFIG_DIR"')
    expect(files).not.toContain(".credentials.json")
  })
})

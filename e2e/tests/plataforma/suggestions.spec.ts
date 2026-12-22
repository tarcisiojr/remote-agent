import { makeTeam, shareWith, suggest } from "../../support/sharing.ts"
import { expect, test } from "../../support/test.ts"
import { expectConnected, openSession, signIn } from "../../support/ui.ts"

const CLAUDE = { agent: "Claude Code", prompt: "claude>" }

// Aceitar pede um agente que a plataforma saiba ler, e homologá-lo vale para todos.
test.describe("com o Claude Code homologado", () => {
  test.beforeAll(({ admin }) => admin.send("PUT", "/api/v1/agents", { enabled: ["eco", "claude"], default: "eco" }))
  test.afterAll(({ admin }) => admin.send("PUT", "/api/v1/agents", { enabled: ["eco"], default: "eco" }))

  test("a sugestão só chega ao agente quando a dona aceita, com ele parado", async ({ admin, page, browser, newPerson }) => {
    test.setTimeout(150_000)
    const [ana, duda] = [await newPerson("Ana"), await newPerson("Duda")]
    await makeTeam(admin, [ana, duda])
    const { id } = await ana.createSandbox({ title: "Revisão" })
    await signIn(page, ana)
    await expectConnected(page, "Revisão")
    const terminal = await openSession(page, "Revisão", "par", CLAUDE)
    await terminal.type("primeira instrução")
    await terminal.expectText("anotado")
    const { guest, shareId } = await shareWith(browser, ana, duda, id, "par", "suggest")
    const panel = page.getByRole("dialog", { name: "Sugestões para o agente" })
    const openPanel = () => page.getByRole("button", { name: "Sugestões (1)" }).click()
    const accept = panel.getByRole("button", { name: "Aceitar a sugestão de Duda" })

    await test.step("a chegada avisa, sem abrir o painel nem tirar o foco do terminal", async () => {
      await page.getByRole("textbox", { name: "Terminal input" }).focus()
      await suggest(guest, "/rode os testes\ncom calma;")
      await expect(guest.getByText(/Esperando Ana/)).toBeVisible()
      await expect(page.getByText("Duda sugeriu um texto")).toBeVisible()
      await expect(panel).toBeHidden()
      await expect(page.getByRole("textbox", { name: "Terminal input" })).toBeFocused()
      expect(await terminal.text()).not.toContain("com calma")
    })

    await test.step("aceita, o agente recebe a linha que a dona leu", async () => {
      const line = "Sugestão de Duda: /rode os testes com calma;"
      await openPanel()
      await expect(panel.getByText(line, { exact: true })).toBeVisible()
      // Sem precisar dizer que a linha está vazia: o que o terminal responde sozinho não é rascunho.
      await accept.click()
      await expect(page.getByText("O agente recebeu a sugestão de Duda")).toBeVisible()
      await terminal.expectText(`claude> ${line}`)
      await expect(page.getByRole("textbox", { name: "Terminal input" })).toBeFocused()
      await expect(guest.getByText(/Ana aceitou, e o agente recebeu/).last()).toBeVisible()
    })

    await test.step("com o agente pedindo permissão, não dá para aceitar", async () => {
      await terminal.type("pedir")
      await terminal.expectText("permitir>")
      await suggest(guest, "apague tudo")
      await openPanel()
      await expect(panel.getByText(/o Enter da sugestão responderia por você/)).toBeVisible()
      await expect(accept).toHaveAttribute("aria-disabled", "true")
      // Também por fora da tela.
      const list = await duda.api.send<{ suggestions: { id: string; digest: string; state: string }[] }>(
        "GET",
        `/api/v1/shared-sessions/${shareId}/suggestions`
      )
      const { id: waiting, digest } = list.suggestions.find((s) => s.state === "pending")!
      const answer = await ana.api.fetch("POST", `/api/v1/sandboxes/${id}/suggestions/${waiting}/accept`, { digest, lineEmpty: true })
      expect(answer.status()).toBe(409)
      expect(await answer.json()).toMatchObject({ error: { code: "agent_waiting" } })
      expect(await terminal.text()).not.toContain("apague tudo")
      await page.keyboard.press("Escape")
    })

    await test.step("respondida a permissão, o que a dona digitou pede uma confirmação", async () => {
      await terminal.type("1")
      await terminal.expectText("respondido: 1")
      await openPanel()
      await accept.click()
      await panel.getByRole("button", { name: /^A linha está vazia, enviar/ }).click()
      await terminal.expectText("claude> Sugestão de Duda: apague tudo")
    })
    await guest.context().close()
  })
})

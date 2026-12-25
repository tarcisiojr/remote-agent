import { randomBytes, randomUUID } from "node:crypto"
import type { Page } from "@playwright/test"

import type { Api } from "../../support/api.ts"
import { containerOf } from "../../support/access.ts"
import { docker, sandboxResources } from "../../support/docker.ts"
import { REPO_URL } from "../../support/platform.ts"
import { commitMessage, fileIn, pushFile } from "../../support/scm.ts"
import { expect, test } from "../../support/test.ts"
import { expectConnected, openSection, openSession, signIn } from "../../support/ui.ts"

/** Muda a regra na organização; sem valor, ela volta ao padrão, que é proibido. */
async function setRule(admin: Api, webEditor: boolean | null) {
  const { name, policy } = await admin.send<{ name: string; policy: { sandbox?: object } }>("GET", "/api/v1/organization")
  await admin.send("PUT", "/api/v1/organization", { name, policy: { ...policy, sandbox: { ...policy.sandbox, webEditor } } })
}

const editorsOf = async (id: string) =>
  (await docker("ps", "-aq", "--filter", `label=remote-agents.web-editor-of=${id}`)).split("\n").filter(Boolean)

/** Inicia pela janela "Abrir no editor" e devolve a aba dele, com os arquivos na tela. */
async function openEditor(app: Page): Promise<Page> {
  const dialog = app.getByRole("dialog", { name: "Abrir no editor" })
  await dialog.getByRole("button", { name: /^Iniciar/ }).click()
  const link = dialog.getByRole("link", { name: "Abrir em outra aba" })
  await expect(link).toBeVisible({ timeout: 60_000 })
  const [tab] = await Promise.all([app.waitForEvent("popup"), link.click()])
  await expect(tab.getByRole("treeitem", { name: /LEIAME\.md/ })).toBeVisible({ timeout: 60_000 })
  return tab
}

/** Commita tudo o que mudou, em Source Control. */
async function commitAll(tab: Page, message: string) {
  await tab.getByRole("treeitem", { name: /^Changes/ }).hover()
  await tab.getByRole("button", { name: "Stage All Changes" }).first().click()
  await expect(tab.getByRole("treeitem", { name: /^Staged Changes/ })).toBeVisible()
  await tab.locator(".scm-editor").click()
  await tab.keyboard.type(message)
  await tab.keyboard.press("Control+Enter")
}

/** Roda um comando do editor pela paleta. */
async function runCommand(tab: Page, name: string) {
  await tab.keyboard.press("F1")
  await tab.locator(".quick-input-widget input").first().fill(`>${name}`)
  await tab.getByRole("option", { name: new RegExp(`^${name.replace(/[.]/g, "\\.")}`) }).first().click()
}

/** O que havia quando a sugestão não veio, para a falha se explicar sem o trace. */
async function whyNoSuggestion(tab: Page, editor: string): Promise<string> {
  const shown = async (selector: string) => JSON.stringify((await tab.locator(selector).allInnerTexts()).join(" / ").slice(0, 600))
  // Sem o ps: a imagem da sandbox pode não o ter.
  const inside = await docker(
    "exec",
    editor,
    "sh",
    "-c",
    `echo "tsserver: $(cat /proc/[0-9]*/cmdline 2>/dev/null | tr '\\0' '\\n' | grep -c 'tsserver.js$') processos"
     find /tmp /home /run /var -name remoteexthost.log 2>/dev/null | while read -r log; do tail -n 25 "$log"; done`
  ).catch((err: unknown) => `sem resposta do ambiente: ${String(err)}`)
  return [
    `texto do editor: ${await shown(".monaco-editor .view-lines")}`,
    `lista de sugestões: ${await shown(".suggest-widget")}`,
    `extensões, no ambiente do editor:\n${inside}`,
  ].join("\n")
}

test.afterEach(({ admin }) => setRule(admin, null))

test("o dono edita, commita e envia no navegador, sem terminal, e a regra desligada encerra na hora", { tag: "@editor" }, async ({
  app,
  person,
  admin,
  newPerson,
  browser,
}) => {
  test.setTimeout(300_000)
  const title = `Editor web ${randomUUID().slice(0, 6)}`
  const boss = await newPerson("Gil", "admin")
  await person.api.send("POST", "/api/v1/connections", {
    provider: "gitlab",
    token: `token-ana-${randomBytes(4).toString("hex")}`,
    name: "Pessoal",
    repositories: { all: true, only: [] },
  })
  const { id } = await person.createSandbox({ title, repoUrl: REPO_URL })
  const path = `/api/v1/sandboxes/${id}/web-editor`
  const sandbox = await containerOf(id)
  const inside = (command: string) => docker("exec", sandbox, "bash", "-lc", `cd ~/workspace && ${command}`)
  await inside(`printf 'export const saudacao = { bomDia: "bom dia", boaNoite: "boa noite" }\\n' > textos.ts && printf 'import { saudacao } from "./textos"\\n' > tela.ts`)
  await expectConnected(app, title)
  await openSession(app, title, "editar")
  const button = app.getByRole("button", { name: /^Abrir no editor/ })
  const dialog = app.getByRole("dialog", { name: "Abrir no editor" })

  await test.step("vem desligado: sem botão, e a API recusa", async () => {
    await expect(button).toHaveCount(0)
    expect((await person.api.fetch("POST", path)).status()).toBe(403)
    expect(await editorsOf(id)).toEqual([])
  })

  await setRule(admin, true)
  await app.reload()
  await button.click()
  const tab = await openEditor(app)
  const address = new URL(tab.url())

  await test.step("ninguém mais o abre, nem com o endereço", async () => {
    const bia = await newPerson("Bia")
    for (const api of [admin, boss.api, bia.api]) expect((await api.fetch("POST", path)).status()).toBe(404)
    const stranger = await (await browser.newContext()).newPage()
    await stranger.goto(address.origin)
    await expect(stranger.getByLabel("E-mail"), "sem login, a plataforma pede um").toBeVisible()
    await signIn(stranger, bia)
    await expect(stranger.getByRole("button", { name: "Nova sandbox" })).toBeVisible()
    const answer = await stranger.goto(address.origin)
    expect(answer?.status(), "com o login de outra pessoa, recusa").toBe(404)
    await stranger.context().close()
  })

  await test.step("o ambiente dele só tem o workspace", async () => {
    const [editor] = await editorsOf(id)
    const { Config, HostConfig, Mounts } = JSON.parse(await docker("inspect", "-f", "{{json .}}", editor)) as {
      Config: { Env: string[] }
      HostConfig: { Memory: number; CapDrop: string[] }
      Mounts: { Destination: string; RW: boolean }[]
    }
    expect(HostConfig).toMatchObject({ Memory: 2 * 1024 ** 3, CapDrop: ["ALL"] })
    expect(Mounts.map((m) => `${m.Destination} ${m.RW}`).sort()).toEqual(["/home/dev/workspace true", "/opt/web-editor false"])
    const names = Config.Env.map((v) => v.split("=")[0])
    expect(names.filter((n) => /CREDENTIAL|SECRET|KEY|USER_ENV|CLAUDE|ANTHROPIC/.test(n))).toEqual([])
    expect((await docker("exec", editor, "id", "-u")).trim()).not.toBe("0")
    const login = await docker("exec", editor, "sh", "-c", "find /home/dev -path /home/dev/workspace -prune -o -type f -newer /etc/hostname -print")
    expect(login, "nada foi posto fora do workspace").toBe("")
  })

  await test.step("sem terminal, depurador nem loja", async () => {
    await expect(tab.getByRole("menuitem", { name: "File" })).toBeVisible()
    for (const name of ["Terminal", "Run"]) await expect(tab.getByRole("menuitem", { name, exact: true })).toBeHidden()
    for (const name of [/^Run and Debug/, /^Extensions/]) await expect(tab.getByRole("tab", { name })).toBeHidden()
  })

  await test.step("completa o código do projeto, e salva sozinho no workspace", async () => {
    await tab.getByRole("treeitem", { name: /^tela\.ts/ }).dblclick()
    const code = tab.locator(".monaco-editor .view-lines").first()
    await expect(code).toContainText("textos")
    await code.click()
    await tab.keyboard.press("Control+End")
    await tab.keyboard.type("export const texto = saudacao.boa")
    // Enquanto a linguagem sobe, a lista abre sem as sugestões dela, e não se corrige sozinha.
    // Fechá-la com "Loading..." cancelaria o pedido: só se pede de novo depois da resposta.
    const list = tab.locator(".suggest-widget")
    const [editor] = await editorsOf(id)
    try {
      await expect(async () => {
        await tab.keyboard.press("Escape")
        await tab.keyboard.press("Control+Space")
        // O aviso de lista vazia fica na página, escondido, também quando há sugestões.
        await expect(list.getByText(/boaNoite|No suggestions/).filter({ visible: true }).first()).toBeVisible({ timeout: 20_000 })
        await expect(list.getByText("boaNoite").first()).toBeVisible({ timeout: 1_000 })
      }).toPass({ timeout: 60_000 })
    } catch (err) {
      throw new Error(`a sugestão do projeto não apareceu\n${await whyNoSuggestion(tab, editor)}`, { cause: err })
    }
    await tab.keyboard.press("Enter")
    await expect.poll(() => inside("cat tela.ts")).toContain("saudacao.boaNoite")
  })

  await test.step("o commit sai em nome da pessoa e aparece em Mudanças", async () => {
    await tab.getByRole("tab", { name: /^Source Control/ }).click()
    await commitAll(tab, "feat: texto da tela")
    await expect.poll(() => inside("git log -1 --format='%s|%ae|%b'")).toContain(`feat: texto da tela|${person.email}|`)
    expect(await inside("git log -1 --format=%B")).not.toMatch(/Co-authored-by|agent/i)
    await app.keyboard.press("Escape")
    await app.getByRole("button", { name: /^Mudanças/ }).click()
    await expect(app.getByRole("dialog", { name: "Mudanças" }).getByText(/feat: texto da tela/)).toBeVisible()
    await app.keyboard.press("Escape")
  })

  const branch = `ana/tela-${randomUUID().slice(0, 6)}`
  // O nome acessível do botão é a dica dele, com o branch: procura-se pelo texto.
  const action = (text: string) => tab.locator(".scm-view .monaco-button", { hasText: text })
  const sync = async () => {
    await action("Sync Changes").click()
    const notice = tab.locator(".monaco-dialog-box")
    await notice.getByRole("button", { name: "OK", exact: true }).click()
    return notice
  }
  const pushes = async () => {
    const { results } = await admin.send<{ results: { action: string; target: string; detail: string }[] }>("GET", "/api/v1/audit?_limit=200")
    return results.filter((e) => e.action === "git.push" && e.target === id).map((e) => e.detail)
  }

  await test.step("o envio ao branch protegido é recusado, com o motivo na tela", async () => {
    const notice = await sync()
    await expect(notice).toContainText("não deixa publicar direto em main; envie para outro branch", { timeout: 30_000 })
    await tab.keyboard.press("Escape")
    await expect(notice).toBeHidden()
    expect(await pushes()).toEqual([expect.stringMatching(/recusado: branch protegido main pelo editor no navegador/)])
  })

  await test.step("publica outro branch, em nome da pessoa, e traz o que chegou nele", async () => {
    await runCommand(tab, "Git: Create Branch...")
    await tab.locator(".quick-input-widget input").first().fill(branch)
    await tab.keyboard.press("Enter")
    await action("Publish Branch").click()
    await expect.poll(() => fileIn("acme/api", branch, "tela.ts").catch(() => ""), { timeout: 30_000 }).toContain("boaNoite")
    expect(await commitMessage("acme/api", branch)).toBe("feat: texto da tela")
    const [last] = await pushes()
    expect(last).toContain(`${branch} `)
    expect(last).toContain(`pelo editor no navegador editor=wed-`)
    expect(last).toContain(`aberto_por=${person.email}`)
    expect(last).not.toMatch(/agente|sessão|modo=/)

    await pushFile("acme/api", branch, "da-bia.txt", "veio do servidor")
    await runCommand(tab, "Git: Pull")
    await expect.poll(() => inside("cat da-bia.txt").catch(() => ""), { timeout: 30_000 }).toContain("veio do servidor")
  })

  await test.step("com commits dos dois lados, sincronizar junta e envia", async () => {
    await pushFile("acme/api", branch, "da-bia-2.txt", "outro da Bia")
    await inside("echo minha > da-ana.txt")
    await commitAll(tab, "feat: arquivo da Ana")
    await sync()
    await expect.poll(() => fileIn("acme/api", branch, "da-ana.txt").catch(() => ""), { timeout: 30_000 }).toContain("minha")
    expect(await fileIn("acme/api", branch, "da-bia-2.txt")).toContain("outro da Bia")
    expect(await commitMessage("acme/api", branch)).toMatch(/^Merge branch/)
  })

  await test.step("no mesmo arquivo, o conflito fica à vista, e resolvido ele segue", async () => {
    await pushFile("acme/api", branch, "da-ana.txt", "da Bia")
    await inside("echo da Ana > da-ana.txt")
    await commitAll(tab, "feat: muda o arquivo da Ana")
    await sync()
    await expect(tab.getByText(/merge conflicts/i).filter({ visible: true }).first()).toBeVisible({ timeout: 30_000 })
    await expect(tab.getByRole("treeitem", { name: /^Merge Changes/ })).toBeVisible()
    await inside("echo das duas > da-ana.txt")
    await runCommand(tab, "Git: Stage All Merge Changes")
    await expect(tab.getByRole("treeitem", { name: /^Staged Changes/ })).toBeVisible()
    await tab.locator(".scm-editor").click()
    await tab.keyboard.press("Control+Enter")
    await sync()
    await expect.poll(() => fileIn("acme/api", branch, "da-ana.txt"), { timeout: 30_000 }).toContain("das duas")
  })

  await test.step("quem administra vê quantos encerra, e a tela do dono diz o motivo", async () => {
    const page = await (await browser.newContext()).newPage()
    await signIn(page, boss)
    await openSection(page, "Segurança")
    await page.getByRole("combobox", { name: "Editor no navegador", exact: true }).click()
    await page.getByRole("option", { name: "Padrão (proibido)" }).click()
    const confirm = page.getByRole("alertdialog")
    await expect(confirm).toContainText("1 editor aberto agora")
    await button.click()
    await expect(dialog.getByRole("button", { name: "Encerrar o editor" })).toBeVisible()
    await confirm.getByRole("button", { name: "Proibir e encerrar" }).click()
    await expect.poll(() => editorsOf(id)).toEqual([])
    await expect(dialog.getByRole("status")).toContainText("O editor foi encerrado")
    await tab.reload()
    await expect(tab.getByText(/encerrado/)).toBeVisible()
    expect((await person.api.fetch("POST", path)).status()).toBe(403)
    await app.reload()
    await expectConnected(app, title)
    await expect(button).toHaveCount(0)
    expect(await inside("cat tela.ts"), "o que foi salvo continua").toContain("boaNoite")
    await page.context().close()
  })

  await test.step("religada, abre outro; apagar a sandbox o leva junto", async () => {
    await setRule(admin, true)
    await app.reload()
    await button.click()
    const again = await openEditor(app)
    expect(new URL(again.url()).host, "cada editor tem o próprio endereço").not.toBe(address.host)
    await dialog.getByRole("button", { name: "Encerrar o editor" }).click()
    await expect(dialog.getByRole("status")).toContainText("você o encerrou")
    await expect.poll(() => editorsOf(id)).toEqual([])
    await person.api.send("POST", path)
    await expect.poll(async () => (await editorsOf(id)).length).toBe(1)
    await person.api.send("DELETE", `/api/v1/sandboxes/${id}`)
    await expect.poll(async () => [...(await editorsOf(id)), ...(await sandboxResources(id)).containers]).toEqual([])
  })
})

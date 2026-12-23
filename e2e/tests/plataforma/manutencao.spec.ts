import type { Page } from "@playwright/test"

import type { Api } from "../../support/api.ts"
import { docker, sandboxResources } from "../../support/docker.ts"
import { REPO_URL } from "../../support/platform.ts"
import { pushFile, readsFromScm } from "../../support/scm.ts"
import { expect, test, type Person } from "../../support/test.ts"
import { expectConnected, signIn } from "../../support/ui.ts"

const TRIAL_MS = 150_000

/** Uma versão que só muda os comandos do teste. */
const withChecks = (name: string, ...checks: string[]) =>
  JSON.stringify({ name, customizations: { "remote-agents": { checks } } }, null, 2)

async function save(page: Page, content: string) {
  await page.getByLabel("devcontainer.json", { exact: true }).fill(content)
  await page.getByRole("button", { name: "Salvar versão" }).click()
}

async function openEditor(page: Page, owner: Person, name: string) {
  await signIn(page, owner)
  await page.getByRole("button", { name: "Configurações" }).click()
  await page
    .getByRole("navigation", { name: "Seções das configurações" })
    .getByRole("button", { name: "Blueprints", exact: true })
    .click()
  await page.getByRole("button", { name: `Abrir blueprint ${name}`, exact: true }).click()
}

/** Abre no editor uma cópia do blueprint do catálogo, com um nome que nenhum outro cenário nem tentativa usa. */
async function openCopy(page: Page, admin: Api, owner: Person) {
  const { results } = await admin.send<{ results: { id: string; source: string }[] }>("GET", "/api/v1/blueprints?_limit=200")
  const original = results.find((b) => b.source === "builtin")!
  const blueprint = await owner.api.send<{ id: string }>("POST", `/api/v1/blueprints/${original.id}/duplicate`)
  const { devcontainer, dockerfile, latestVersion } = await owner.api.send<{
    devcontainer: string
    dockerfile: string
    latestVersion: number
  }>("GET", `/api/v1/blueprints/${blueprint.id}`)
  const name = `Manutenção ${blueprint.id}`
  await owner.api.send("PUT", `/api/v1/blueprints/${blueprint.id}`, {
    devcontainer: JSON.stringify({ ...JSON.parse(devcontainer), name }, null, 2),
    dockerfile,
    baseVersion: latestVersion,
  })
  await openEditor(page, owner, name)
  return { id: blueprint.id, name, version: latestVersion + 1 }
}

test("a versão só vale depois de passar no teste, e a que falha diz por quê", async ({ page, admin, newPerson }) => {
  test.setTimeout(480_000)
  const boss = await newPerson("Rui", "admin")
  await boss.api.send("POST", "/api/v1/connections", {
    provider: "gitlab",
    token: "token-rui",
    name: "Pessoal",
    repositories: { all: true, only: [] },
  })
  const blueprint = await openCopy(page, admin, boss)

  await test.step("a pessoa liga o teste e escolhe o repositório, com a conta dela", async () => {
    await page.getByRole("switch", { name: "Testar antes de publicar" }).click()
    await page.getByLabel("Repositório do teste (opcional)").fill(REPO_URL)
    await expect(page.getByLabel("Conta de código")).toContainText("Pessoal")
    await page.getByRole("button", { name: "Salvar repositório" }).click()
    await expect(page.getByText("Repositório do teste salvo")).toBeVisible()
  })

  await test.step("a versão que passa vale, e o teste leu o repositório com a conta", async () => {
    await save(page, withChecks(blueprint.name, "test -f LEIAME.md"))
    await expect(page.getByText(/Testando a versão \d+|aguarda uma vaga/)).toBeVisible()
    await expect(page.getByText(`Versão ${blueprint.version + 1} em vigor.`)).toBeVisible({ timeout: TRIAL_MS })
    await expect(page.getByText("Passou no teste")).toBeVisible()
    expect(await readsFromScm()).toContainEqual({ repo: "acme/api", account: "rui" })
  })
  const current = blueprint.version + 1

  await test.step("a que falha não vale: a tela diz por quê e mostra a saída", async () => {
    await save(page, withChecks(blueprint.name, "test -f LEIAME.md", "echo faltou-o-modulo; exit 3"))
    const alert = page.getByRole("alert").filter({ hasText: "não passou no teste" })
    await expect(alert).toContainText("terminou com o código 3", { timeout: TRIAL_MS })
    await expect(alert).toContainText(`A versão ${current} continua valendo.`)
    await expect(page.getByText(`Versão ${current} em vigor.`)).toBeVisible()
    await alert.getByRole("button", { name: /^Ver a saída/ }).focus()
    await page.keyboard.press("Enter")
    await expect(page.getByLabel(`Saída do teste da versão ${current + 1}`, { exact: true })).toContainText("faltou-o-modulo")
  })

  await test.step("uma sandbox nova usa a versão que vale", async () => {
    await boss.api.send("POST", "/api/v1/sandboxes", { title: "Depois da falha", blueprint: blueprint.id })
    await expectConnected(page, "Depois da falha")
  })

  await test.step("corrigida, ela passa a valer, e nenhuma sandbox de teste sobra", async () => {
    await save(page, withChecks(blueprint.name, "test -f LEIAME.md", "true"))
    await expect(page.getByText(`Versão ${current + 2} em vigor.`)).toBeVisible({ timeout: TRIAL_MS })
    const trials = () => admin.fetch("GET", "/api/v1/audit?_limit=200").then((r) => r.json() as Promise<{ results: { action: string; target: string; detail: string }[] }>)
    await expect
      .poll(async () => {
        const { results: entries } = await trials()
        const opened = entries.filter((e) => e.action === "sandbox.create" && e.detail.includes(`teste do blueprint=${blueprint.id}`))
        const deleted = new Set(entries.filter((e) => e.action === "sandbox.delete").map((e) => e.target))
        return opened.length === 3 && opened.every((e) => deleted.has(e.target))
      })
      .toBe(true)
  })
})

test("a plataforma refaz a imagem com os mesmos arquivos, e uma edição passa na frente", async ({ page, admin, newPerson }) => {
  test.setTimeout(480_000)
  const owner = await newPerson("Rui")
  const blueprint = await openCopy(page, admin, owner)
  const versions = async () =>
    (await owner.api.send<{ versions: { version: number; status: string; automatic?: boolean; author: string; dockerfile: string }[] }>(
      "GET",
      `/api/v1/blueprints/${blueprint.id}`
    )).versions
  const refresh = page.getByRole("switch", { name: "Atualizar automaticamente" })

  await test.step("sem um Dockerfile não há o que refazer; com ele, a pessoa liga a atualização", async () => {
    await page.getByRole("switch", { name: "Testar antes de publicar" }).click()
    await expect(page.getByText("Este blueprint usa uma imagem pronta. Não há o que refazer.")).toBeVisible()
    await page.getByRole("button", { name: "Adicionar Dockerfile" }).click()
    // O modelo instala um pacote, e o teste não sai para a internet.
    const dockerfile = page.getByLabel("Dockerfile", { exact: true })
    const base = (await dockerfile.inputValue()).split("\n")[0]
    await dockerfile.fill(`${base}\nRUN date > ~/refeita\nUSER dev\n`)
    const devcontainer = page.getByLabel("devcontainer.json", { exact: true })
    const file = JSON.parse(await devcontainer.inputValue()) as { customizations?: { "remote-agents"?: object } }
    // O teste demora o bastante para uma edição chegar no meio dele.
    file.customizations = { "remote-agents": { ...file.customizations?.["remote-agents"], checks: ["sleep 15"] } }
    await save(page, JSON.stringify(file, null, 2))
    await expect(page.getByText(`Versão ${blueprint.version + 1} em vigor.`)).toBeVisible({ timeout: TRIAL_MS })
    await refresh.click()
    await expect(refresh).toBeChecked()
    await expect(page.getByText(/A partir de: .* às 03:00\./)).toBeVisible()
  })
  const [first] = await versions()

  await test.step("a versão refeita tem os mesmos arquivos e só vale depois do teste", async () => {
    await page.getByRole("button", { name: "Atualizar agora" }).click()
    await expect(page.getByText(/Atualização com os mesmos arquivos|Testando a versão/).first()).toBeVisible()
    await expect(page.getByText(`Versão ${first.version + 1} em vigor.`)).toBeVisible({ timeout: TRIAL_MS })
    await expect(page.getByText("Atualizado", { exact: true })).toBeVisible()
    await expect(page.getByText("Há uma versão mais nova.")).toBeHidden()
    expect((await versions())[0]).toMatchObject({ automatic: true, author: "Plataforma", dockerfile: first.dockerfile })
  })

  await test.step("salvar no meio cancela a atualização, e vale o que a pessoa salvou", async () => {
    await page.getByRole("button", { name: "Atualizar agora" }).click()
    await expect(page.getByText(`Testando a versão ${first.version + 2}.`)).toBeVisible({ timeout: TRIAL_MS })
    await page.getByLabel("Dockerfile", { exact: true }).fill(`${first.dockerfile}# editado\n`)
    await page.getByRole("button", { name: "Salvar versão" }).click()
    await expect(page.getByText("Cancelada por uma edição")).toBeVisible()
    await expect(page.getByText(`Versão ${first.version + 3} em vigor.`)).toBeVisible({ timeout: TRIAL_MS })
    expect((await versions()).map((v) => v.status).slice(0, 2)).toEqual(["ready", "failed"])
  })
})

/** Cria uma sandbox pela API e devolve como rodar um comando no workspace dela. */
async function openWorkspace(owner: Person, request: object) {
  const { id } = await owner.api.send<{ id: string }>("POST", "/api/v1/sandboxes", request)
  await expect
    .poll(async () => (await owner.api.send<{ state: string }>("GET", `/api/v1/sandboxes/${id}`)).state, { timeout: 60_000 })
    .toBe("running")
  const [container] = (await sandboxResources(id)).containers
  const run = (command: string) => docker("exec", container, "sh", "-c", `cd "$AGENTD_WORKDIR" && ${command}`)
  return { id, run, remove: () => owner.api.send("DELETE", `/api/v1/sandboxes/${id}`) }
}

test("um blueprint salvo recebe o código novo, e o que não passa deixa o workspace como estava", async ({ page, admin, newPerson }) => {
  test.setTimeout(480_000)
  const owner = await newPerson("Rui")
  await owner.api.send("POST", "/api/v1/connections", {
    provider: "gitlab",
    token: "token-rui",
    name: "Pessoal",
    repositories: { all: true, only: [] },
  })
  // Um branch só deste cenário: os outros leem o mesmo repositório.
  const branch = `salvo-${crypto.randomUUID().slice(0, 8)}`
  await pushFile("acme/api", branch, "lock.txt", "original")
  await pushFile("acme/api", branch, "versao.txt", "um")
  const { results } = await admin.send<{ results: { id: string; source: string }[] }>("GET", "/api/v1/blueprints?_limit=200")
  const builtin = results.find((b) => b.source === "builtin")!
  const name = `Pronto ${branch}`

  const source = await openWorkspace(owner, { title: name, blueprint: builtin.id, repoUrl: REPO_URL, branch })
  await expect.poll(() => source.run("cat versao.txt").catch(() => "")).toBe("um\n")
  await source.run("echo gerado > local.txt")
  const blueprint = await owner.api.send<{ id: string }>("POST", `/api/v1/sandboxes/${source.id}/blueprints`, { name })
  await source.remove()
  const saved = async () =>
    (await docker("volume", "ls", "-q", "--filter", `name=ra-tpl-${blueprint.id}`)).split("\n").filter(Boolean).sort()
  const [first] = await saved()
  // Uma preparação que muda um arquivo do git, como um npm install com o lockfile.
  const { devcontainer } = await owner.api.send<{ devcontainer: string }>("GET", `/api/v1/blueprints/${blueprint.id}`)
  await owner.api.send("PUT", `/api/v1/blueprints/${blueprint.id}`, {
    devcontainer: JSON.stringify({ ...JSON.parse(devcontainer), postStartCommand: "echo preparado > lock.txt" }, null, 2),
    dockerfile: "",
    baseVersion: 0,
  })
  await openEditor(page, owner, name)

  await test.step("a pessoa vê o espaço e o que o workspace leva antes de ligar", async () => {
    await page.getByRole("switch", { name: "Testar antes de publicar" }).click()
    await expect(page.getByText(/escolha acima o repositório de onde ele veio/)).toBeVisible()
    await page.getByLabel("Repositório do teste (opcional)").fill(REPO_URL)
    await page.getByLabel("Branch (opcional)").fill(branch)
    await expect(page.getByLabel("Conta de código")).toContainText("Pessoal")
    await page.getByRole("button", { name: "Salvar repositório" }).click()
    await expect(page.getByText(/O workspace tem \d+/)).toBeVisible()
    await expect(page.getByText(/com o workspace inteiro/)).toBeVisible()
    const refresh = page.getByRole("switch", { name: "Atualizar automaticamente" })
    await refresh.click()
    await expect(refresh).toBeChecked()
  })

  await test.step("a atualização traz o commit novo e mantém o arquivo que só o workspace tinha", async () => {
    const commit = await pushFile("acme/api", branch, "versao.txt", "dois")
    await page.getByRole("button", { name: "Atualizar agora" }).click()
    await expect(page.getByText(`Workspace atualizado no commit ${commit.slice(0, 8)}`)).toBeVisible({ timeout: TRIAL_MS })
    await expect(page.getByText("Versão 2 em vigor.")).toBeVisible()
    const next = await openWorkspace(owner, { title: "Com o código novo", blueprint: blueprint.id })
    expect(await next.run("cat versao.txt local.txt")).toBe("dois\ngerado\n")
    expect(await next.run("git config --get remote.origin.url")).toBe(`${REPO_URL}\n`)
    await next.remove()
  })
  const kept = await saved()
  expect(kept).toHaveLength(2) // o anterior espera quem ainda o copia
  expect(kept).toContain(first)

  await test.step("a sandbox seguinte recebe o código mais novo, com o que a preparação mudou", async () => {
    await pushFile("acme/api", branch, "versao.txt", "três")
    const next = await openWorkspace(owner, { title: "Com o repositório", blueprint: blueprint.id, repoUrl: REPO_URL, branch })
    await expect.poll(() => next.run("cat versao.txt lock.txt local.txt")).toBe("três\npreparado\ngerado\n")
    await next.remove()
  })

  await test.step("um conflito com o remoto falha, diz por quê e não deixa outra cópia", async () => {
    await pushFile("acme/api", branch, "local.txt", "do remoto")
    await page.getByRole("button", { name: "Atualizar agora" }).click()
    const alert = page.getByRole("alert").filter({ hasText: "não passou no teste" })
    await expect(alert).toContainText("o workspace salvo não recebeu o código novo", { timeout: TRIAL_MS })
    await expect(alert).toContainText("A versão 2 continua valendo.")
    await alert.getByRole("button", { name: /^Ver a saída/ }).click()
    await expect(page.getByLabel("Saída do teste da versão 3", { exact: true })).toContainText("local.txt")
    const next = await openWorkspace(owner, { title: "Depois do conflito", blueprint: blueprint.id })
    expect(await next.run("cat versao.txt local.txt")).toBe("dois\ngerado\n")
    await next.remove()
    expect(await saved()).toEqual(kept)
  })
})

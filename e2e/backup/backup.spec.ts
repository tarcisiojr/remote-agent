import { execFile } from "node:child_process"
import { copyFileSync, existsSync, mkdirSync, readdirSync, readFileSync, statSync, writeFileSync } from "node:fs"
import { join } from "node:path"
import { promisify } from "node:util"

import { Api } from "../support/api.ts"
import { BACKUP_IMAGE as IMAGE } from "../support/backup-image.ts"
import { composeCommand, freePort, ROOT, secondPlatform, writeEnv } from "../support/compose.ts"
import { docker } from "../support/docker.ts"
import { adminPassword, platform, REPO_URL } from "../support/platform.ts"
import { receivedByScm } from "../support/scm.ts"
import { expect, test } from "../support/test.ts"

interface Trigger {
  id: string
  webhookUrl: string
  secret: string
}

const OWNER = `remote-agents.instance=${platform.run}`
const SECOND = secondPlatform(platform.run)
const SECRET = "valor-que-so-o-cofre-guarda"

const issue = (iid: number, title: string) => ({
  object_kind: "issue",
  project: { path_with_namespace: "acme/api" },
  user: { id: 7, username: "ana" },
  object_attributes: {
    iid,
    author_id: 7,
    title,
    description: "O total ignora o desconto.",
    url: `https://git.example.com/acme/api/-/issues/${iid}`,
    action: "open",
  },
  labels: [{ title: "agent" }],
})

const envFile = (name: string) => join(platform.dir, name)
const packages = envFile("pacotes")
const identity = envFile("chave")

/** Roda o compose numa das plataformas; devolve o código e tudo o que ele escreveu. */
async function compose(project: string, env: string, args: string[], input = "") {
  const command = composeCommand(project, env, args)
  const user = `${process.getuid?.()}:${process.getgid?.()}`
  const extra = { BACKUP_IMAGE: IMAGE, BACKUP_DIR: packages, BACKUP_IDENTITY: identity, BACKUP_USER: user }
  const running = promisify(execFile)("docker", command.args, { cwd: ROOT, env: { ...process.env, ...command.env, ...extra } })
  running.child.stdin?.end(input)
  return running.then(
    ({ stdout, stderr }) => ({ code: 0, output: stdout + stderr }),
    (err: { code: number; stdout: string; stderr: string }) => ({ code: err.code, output: err.stdout + err.stderr })
  )
}

/** Roda a ferramenta de backup, que precisa dar certo. */
async function backup(project: string, env: string, args: string[], input?: string) {
  const { code, output } = await compose(project, env, ["run", "--rm", "-T", "backup", ...args], input)
  expect(code, output).toBe(0)
  expect(output).not.toContain(SECRET)
  return output
}

test("as falhas deixam o destino intacto e nada em claro", async () => {
  const tests = join(ROOT, "scripts/backup/test_backup.py")
  const isolation = ["--network", "none", "--read-only", "--cap-drop", "ALL", "--tmpfs", "/tmp:mode=1777"]
  const files = ["-v", `${tests}:/testes/test_backup.py:ro`, "-e", "PYTHONPATH=/backup", "--entrypoint", "python3"]
  await docker("run", "--rm", "--init", "--label", OWNER, ...isolation, ...files, IMAGE, "-m", "unittest", "discover", "-s", "/testes")
})

test("sem a AGENT_KEY original, o make restore para antes de mexer em algo", async () => {
  const copy = envFile("outra-copia")
  const env = join(copy, "deploy/compose/.env")
  mkdirSync(join(copy, "deploy/compose"), { recursive: true })
  copyFileSync(join(ROOT, "Makefile"), join(copy, "Makefile"))
  // Se a trava falhasse, o comando não acharia Docker nenhum.
  const restore = () =>
    promisify(execFile)("make", ["restore", "FILE=Makefile", "IDENTITY=Makefile"], { cwd: copy, env: { ...process.env, DOCKER_HOST: "unix:///nenhum" } })
  await expect(restore()).rejects.toMatchObject({ stdout: expect.stringContaining("falta a AGENT_KEY original") })
  expect(existsSync(env)).toBe(false)
  writeFileSync(env, "AGENT_KEY=\n")
  await expect(restore()).rejects.toMatchObject({ stdout: expect.stringContaining("falta a AGENT_KEY original") })
  expect(readFileSync(env, "utf8")).toBe("AGENT_KEY=\n")
})

test("tudo volta em outra plataforma, com a credencial usável", async ({ person }) => {
  const first = envFile(".env")
  // As listas de repositórios fechadas não podem voltar abertas.
  const rule = { all: false, only: ["git.example.com/acme"] }
  const everything = { all: true, only: [] }
  await person.api.send("POST", "/api/v1/connections", { provider: "gitlab", token: "token-ana", repositories: rule })
  const admin = await Api.login(platform.admin.email, adminPassword)
  await admin.send("PUT", "/api/v1/organization/repositories", { ...rule, previous: everything })
  const team = await admin.send<{ id: string }>("POST", "/api/v1/teams", { name: "Pagamentos" })
  await admin.send("PUT", `/api/v1/teams/${team.id}/repositories`, { all: false, only: [], previous: everything })
  await admin.close()
  await person.api.send("PUT", "/api/v1/secrets/CHAVE_DO_TIME", { value: SECRET })
  await person.api.send("PUT", "/api/v1/profiles/me/instructions", { text: "Escreva em português.", version: 0 })
  const playbook = await person.api.send<{ id: string }>("POST", "/api/v1/profiles/me/playbooks", {
    name: "Corrigir",
    text: "Corrija {{parte}}.",
    fields: [{ key: "parte", label: "Parte", type: "text", required: true }],
  })
  const server = {
    name: "docs",
    description: "Busca na documentação.",
    url: "https://git.example.com/mcp/copia",
    headers: [{ name: "Authorization", value: "Bearer chave-copia" }],
    tools: [],
    enabled: true,
    unattended: true,
  }
  await person.api.send("POST", "/api/v1/profiles/me/mcp-servers", server)
  const sandbox = await person.createSandbox({ title: "Corrigir o login", repoUrl: REPO_URL })
  const trigger = await person.api.send<Trigger>("POST", "/api/v1/triggers", {
    repoUrl: REPO_URL,
    label: "agent",
    blueprint: "linux-claude",
    playbook: { id: playbook.id, version: 1, values: { parte: "o carrinho" } },
    variables: { mode: "all" },
  })

  // Uma tarefa espera uma vaga. Aberta a vaga, ela continua na fila: o servidor simulado
  // não conhece a issue 11, e a conferência antes de começar tenta de novo depois.
  const boss = await Api.login(platform.admin.email, adminPassword)
  const { limits } = await boss.send<{ limits: object }>("GET", "/api/v1/limits")
  await boss.send("PUT", "/api/v1/limits", { ...limits, runningPerUser: 1 })
  const queue = async (api: Api) => (await api.send<{ results: { id: string; title: string; reason: string }[] }>("GET", "/api/v1/queue")).results
  const waits = await person.api.http.post(new URL(trigger.webhookUrl).pathname, {
    headers: { "X-Gitlab-Token": trigger.secret },
    data: issue(11, "Trocar a biblioteca de datas"),
  })
  expect(waits.ok(), await waits.text()).toBe(true)
  await expect.poll(async () => (await queue(person.api)).map((i) => i.reason), { timeout: 30_000 }).toEqual(["limit"])
  await boss.send("PUT", "/api/v1/limits", limits)
  await boss.close()

  // Na cópia, a sandbox está suspensa; depois dela, a pessoa volta a trabalhar.
  const change = async (action: string, state: string) => {
    await person.api.send("POST", `/api/v1/sandboxes/${sandbox.id}/${action}`)
    await expect.poll(async () => (await person.api.sandbox(sandbox.id)).state, { timeout: 60_000 }).toBe(state)
  }
  await new Promise((done) => setTimeout(done, 3_000)) // tempo ligada, para o uso ter o que contar
  await change("suspend", "suspended")
  const runSeconds = async (api: Api) => (await api.send<{ totals: { runSeconds: number } }>("GET", "/api/v1/usage")).totals.runSeconds
  const copied = await runSeconds(person.api)
  expect(copied).toBeGreaterThanOrEqual(3)
  const copiedAt = Date.now()

  mkdirSync(packages, { mode: 0o700 })
  await docker("run", "--rm", "--label", OWNER, "--user", `${process.getuid?.()}:${process.getgid?.()}`, "-v", `${platform.dir}:/saida`,
    "--entrypoint", "age-keygen", IMAGE, "-o", `/saida/chave`)
  const recipient = /public key: (age1\w+)/.exec(readFileSync(identity, "utf8"))![1]
  await backup(platform.run, first, ["criar", "--chave", recipient])
  const [name, ...others] = readdirSync(packages)
  expect(others).toEqual([])
  expect(statSync(join(packages, name)).mode & 0o777).toBe(0o600)
  const restore = ["restaurar", `/pacotes/${name}`]
  await change("resume", "running")

  // A cópia não pode cair por engano na plataforma que está no ar.
  const refused = await compose(platform.run, first, ["run", "--rm", "-T", "backup", ...restore])
  expect(refused.code).toBe(1)
  expect(refused.output).toContain("pare o control plane")

  // Outra instalação: banco, cofre e senhas novos; só a AGENT_KEY é a mesma.
  const second = envFile(".env-b")
  const port = await freePort()
  const kept = Object.fromEntries(
    readFileSync(first, "utf8").split("\n").filter(Boolean).map((line) => [line.split("=")[0], line.slice(line.indexOf("=") + 1)])
  )
  await writeEnv(second, {
    AGENT_KEY: kept.AGENT_KEY,
    ADMIN_EMAIL: kept.ADMIN_EMAIL,
    ADMIN_PASSWORD: kept.ADMIN_PASSWORD,
    WEB_PORT: port,
    E2E_DIR: platform.dir,
    SANDBOX_IMAGE: kept.SANDBOX_IMAGE,
  })
  const up = async (...services: string[]) => {
    const { code, output } = await compose(SECOND, second, ["up", "-d", "--no-build", "--wait", "--wait-timeout", "120", ...services])
    expect(code, output).toBe(0)
  }
  await up("postgres", "openbao")
  await backup(SECOND, second, ["verificar", restore[1]])
  await backup(SECOND, second, restore)
  const restoredAt = Date.now()
  await up()

  const url = `http://localhost:${port}`
  await expect.poll(() => fetch(`${url}/api/healthz`).then((r) => r.ok, () => false), { timeout: 60_000 }).toBe(true)
  const ana = await Api.login(person.email, person.password, undefined, url)
  // As duas usam o mesmo Docker: o banco dizia suspensa, e o control plane viu que está ligada.
  expect(await ana.sandbox(sandbox.id)).toMatchObject({ title: "Corrigir o login", repoUrl: REPO_URL, state: "running" })
  // O uso volta com a cópia. O tempo entre ela e a restauração, em que a sandbox também esteve ligada, não conta.
  const counted = (await runSeconds(ana)) - copied
  const sinceRestored = (Date.now() - restoredAt) / 1000
  expect(restoredAt - copiedAt, "tempo que distingue contar de não contar").toBeGreaterThan(2_000)
  expect(counted).toBeGreaterThanOrEqual(0)
  expect(counted).toBeLessThanOrEqual(sinceRestored + 1)
  expect(await ana.send("GET", "/api/v1/connections")).toMatchObject({ results: [{ repositories: rule }] })
  const root = await Api.login(platform.admin.email, adminPassword, undefined, url)
  expect(await root.send("GET", "/api/v1/organization/repositories")).toEqual(rule)
  expect(await root.send("GET", `/api/v1/teams/${team.id}/repositories`)).toEqual({ all: false, only: [] })
  await root.close()
  expect(JSON.stringify(await ana.send("GET", "/api/v1/secrets"))).toContain("CHAVE_DO_TIME")
  expect(await ana.send("GET", "/api/v1/profiles/me")).toMatchObject({
    instructions: { version: 1, files: { "instructions.md": "Escreva em português." } },
  })
  expect(await ana.send("GET", "/api/v1/playbooks")).toMatchObject({ playbooks: [{ id: playbook.id, version: 1 }] })
  expect(await ana.send("GET", "/api/v1/triggers")).toMatchObject({
    results: [{ instructions: "Corrija o carrinho.", playbook: { id: playbook.id, version: 1 } }],
  })
  // O servidor MCP volta desligado e sem credencial: ela pode ter sido trocada depois da cópia.
  const mcp = await ana.send<{ items: { id: string; version: number }[] }>("GET", "/api/v1/profiles/me/mcp-servers")
  expect(mcp.items).toMatchObject([{ name: "docs", headers: ["Authorization"], enabled: false, unattended: false, ready: false }])
  const [{ id: mcpId, version }] = mcp.items
  const without = { ...server, version, headers: [{ name: "Authorization" }] }
  expect((await ana.fetch("PUT", `/api/v1/mcp-servers/${mcpId}`, without)).ok()).toBe(false)
  await ana.send("PUT", `/api/v1/mcp-servers/${mcpId}`, { ...server, version })
  // Logo ao subir, o proxy de saída ainda não tem a lista de rede, e a plataforma pede para esperar.
  const testMcp = () => ana.fetch("POST", `/api/v1/mcp-servers/${mcpId}/test`)
  await expect.poll(async () => (await (await testMcp()).text()).includes("network_not_ready"), { timeout: 30_000 }).toBe(false)
  expect(await (await testMcp()).json()).toMatchObject({ tools: [{ name: "apagar" }, { name: "buscar" }] })
  expect(await ana.send("GET", `/api/v1/triggers/${trigger.id}/webhook`)).toMatchObject({ secret: trigger.secret })

  // A tarefa que esperava pode ter sido feita depois da cópia: só começa se uma pessoa
  // confirmar, e sai da fila sem repetir nada na issue.
  const [waiting, ...more] = await queue(ana)
  expect(more).toEqual([])
  expect(waiting).toMatchObject({ title: "Trocar a biblioteca de datas", reason: "restored" })
  await ana.send("POST", `/api/v1/tasks/${waiting.id}/cancel`)
  expect(await queue(ana)).toEqual([])

  // A issue chega pelo webhook antigo; clonar e comentar usam a credencial do cofre.
  const outside = await Api.anonymous(url)
  const hook = new URL(trigger.webhookUrl).pathname
  const accepted = await outside.http.post(hook, { headers: { "X-Gitlab-Token": trigger.secret }, data: issue(12, "Corrigir o total") })
  expect(accepted.ok(), await accepted.text()).toBe(true)
  await outside.close()
  await expect
    .poll(async () => (await receivedByScm(SECOND)).map((r) => r.path), { timeout: 60_000 })
    .toContain("/projects/acme/api/issues/12/notes")
  const { results } = await ana.send<{ results: { id: string; state: string; connected: boolean }[] }>("GET", "/api/v1/sandboxes")
  const task = results.find((s) => s.id !== sandbox.id)!
  await expect.poll(async () => (await ana.sandbox(task.id)).connected, { timeout: 60_000 }).toBe(true)
  const cloned = await docker("ps", "-q", "--filter", `label=remote-agents.sandbox=${task.id}`)
  await expect
    .poll(() => docker("exec", cloned.trim(), "sh", "-c", "cat ~/workspace/LEIAME.md ~/workspace/*/LEIAME.md 2>/dev/null || true"))
    .toContain("repositório da acme")
  // A cópia não diz se a pessoa fechou depois as variáveis das tarefas: a restauração as fecha.
  expect(await ana.send("GET", "/api/v1/triggers")).toMatchObject({ results: [{ variables: { mode: "none" } }] })
  expect(await ana.send("GET", `/api/v1/sandboxes/${task.id}/variables`)).toMatchObject({
    items: [],
    task: { mode: "none", held: ["CHAVE_DO_TIME"] },
  })
  expect(await docker("exec", cloned.trim(), "env")).not.toContain(SECRET)
  // O segredo continua usável: chega à sandbox que a própria pessoa abre.
  const { id: own } = await ana.send<{ id: string }>("POST", "/api/v1/sandboxes", { blueprint: "linux-claude", title: "Minha" })
  await expect.poll(async () => (await ana.sandbox(own)).connected, { timeout: 60_000 }).toBe(true)
  const opened = await docker("ps", "-q", "--filter", `label=remote-agents.sandbox=${own}`)
  expect(await docker("exec", opened.trim(), "env")).toContain(SECRET)

  expect((await receivedByScm(SECOND)).filter((r) => r.path.includes("/issues/11"))).toEqual([])

  // No Docker da segunda só existem a sandbox da tarefa e a nova: a restaurada aparece como faltando.
  const listed = await docker("ps", "-a", "--filter", `label=remote-agents.instance=${SECOND}`, "--format", '{{.Label "remote-agents.sandbox"}}')
  const compared = await backup(SECOND, second, ["sandboxes"], listed)
  expect(compared).toMatch(new RegExp(`só no banco.*: 1\\n  ${sandbox.id}\\n`))
  expect(compared).toMatch(/só no Docker.*: 0\n/)
  await ana.close()
})

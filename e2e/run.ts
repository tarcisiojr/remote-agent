/**
 * Sobe uma plataforma descartável, roda os cenários nela e apaga tudo, também
 * em falha e em Ctrl+C. Uso: make e2e (ver docs/development/testes-e2e.md).
 *
 * Cada execução tem um nome só dela, que é o projeto do compose, a instância do
 * control plane (CP_INSTANCE_ID) e o prefixo das redes. A limpeza só procura
 * por esse nome: outra plataforma no mesmo Docker não é tocada.
 */
import { chmodSync, createWriteStream, mkdirSync, readdirSync, readFileSync, rmSync, writeFileSync } from "node:fs"
import { spawn, type ChildProcess } from "node:child_process"
import { createHash, randomBytes } from "node:crypto"
import { hostname } from "node:os"
import { join } from "node:path"

import { composeCommand, freePort, ROOT, secondPlatform, writeEnv } from "./support/compose.ts"

const RUNS = join(import.meta.dirname, ".run")
const IMAGES = "remote-agents-e2e"
const ADMIN_EMAIL = "admin@example.com"

// O nome traz a máquina e o processo: assim dá para saber se o dono das sobras
// de uma execução morta à força (kill -9) ainda está vivo.
const MACHINE = `ra-e2e-${createHash("sha256").update(hostname()).digest("hex").slice(0, 6)}`
const id = `${MACHINE}-${process.pid}-${randomBytes(3).toString("hex")}`
const runDir = join(RUNS, id)
/** Binários, interface e segredos: apagados sempre. */
const platformDir = join(runDir, "platform")
/** Traces, prints e logs: ficam só se algo falhar. */
const reportDir = join(runDir, "report")

/** O ritmo das rotinas nos cenários; os do backup ficam com o de fábrica. */
const ROUTINES = {
  // Mais que os 90 s de um cenário comum, para não suspender a sandbox no meio
  // dele. Quem testa a suspensão encurta o prazo só enquanto a espera.
  CP_IDLE_TIMEOUT: "2m",
  // Curtos sem risco para os outros: a primeira só muda quando se olha, e uma
  // sandbox sem conexão só é dada por perdida se o Docker disser que ela sumiu.
  CP_IDLE_CHECK_INTERVAL: "5s",
  CP_LOST_AFTER: "10s",
}

const children = new Set<ChildProcess>()
let interrupted = false
let cleaning = false

class StepError extends Error {}

interface RunOptions {
  /** Onde a saída vai; sem ele, aparece no terminal. */
  log?: string
  /** Variáveis a mais; undefined tira a que existir. */
  env?: Record<string, string | undefined>
  /** Continua mesmo depois de Ctrl+C: é a limpeza. */
  protectedStep?: boolean
}

/** Roda um comando e devolve a saída padrão; falha se ele falhar. */
function run(command: string, args: string[], options: RunOptions & { show?: boolean } = {}): Promise<string> {
  return new Promise((done, fail) => {
    if (interrupted && !options.protectedStep) {
      fail(new StepError("interrompido"))
      return
    }
    const child = spawn(command, args, {
      cwd: ROOT,
      env: { ...process.env, ...options.env },
      stdio: options.show ? "inherit" : ["ignore", "pipe", "pipe"],
      // Fora do grupo do terminal, um segundo Ctrl+C não interrompe a limpeza.
      detached: options.protectedStep,
    })
    if (!options.protectedStep) children.add(child)
    let out = ""
    let tail = ""
    const log = options.log ? createWriteStream(join(reportDir, options.log), { flags: "a" }) : null
    child.stdout?.on("data", (chunk: Buffer) => {
      out += chunk.toString()
      log?.write(chunk)
    })
    child.stderr?.on("data", (chunk: Buffer) => {
      tail = (tail + chunk.toString()).slice(-4000)
      log?.write(chunk)
    })
    child.on("error", (err) => fail(new StepError(`${command}: ${err.message}`)))
    child.on("close", (code) => {
      children.delete(child)
      log?.end()
      if (code === 0) done(out.trim())
      else fail(new StepError(`${command} ${args.slice(0, 3).join(" ")} terminou com ${code}\n${tail || out.slice(-4000)}`))
    })
  })
}

const docker = (args: string[], options: RunOptions = {}) => run("docker", args, options)
const lines = (text: string) => [...new Set(text.split("\n").filter(Boolean))]

function stopChildren() {
  for (const child of children) child.kill("SIGTERM")
}

/** Espera todos; se um falha, interrompe os outros, que escreveriam depois da limpeza. */
async function together<T extends unknown[]>(work: [...{ [K in keyof T]: Promise<T[K]> }]): Promise<T> {
  try {
    return (await Promise.all(work)) as T
  } catch (err) {
    stopChildren()
    await Promise.allSettled(work)
    throw err
  }
}

async function step<T>(name: string, work: () => Promise<T>): Promise<T> {
  const start = Date.now()
  const result = await work()
  console.log(`  ${((Date.now() - start) / 1000).toFixed(0).padStart(4)}s  ${name}`)
  return result
}

// ---------------------------------------------------------------- preparação

async function buildBinaries(arch: string) {
  const env = { GOOS: "linux", GOARCH: arch, CGO_ENABLED: "0" }
  const commands = ["controlplane", "relay", "egress", "agentd"].map((c) => `./cmd/${c}`)
  await run("go", ["build", "-trimpath", "-ldflags", "-s -w", "-o", join(platformDir, "bin") + "/", ...commands], {
    env,
    log: "go-build.log",
  })
}

async function buildWeb() {
  // A trava do Vite impede dois builds do projeto na mesma saída; aqui cada execução tem a sua.
  const args = ["--dir", "web", "exec", "vite", "build", "--bypass-lock", "--outDir", join(platformDir, "web"), "--emptyOutDir"]
  await run("pnpm", args, { log: "web-build.log" })
}

/** O ra-editor desta máquina, onde a imagem web o serve: os cenários o baixam como a pessoa faria. */
async function buildEditor() {
  const system = await run("go", ["env", "GOHOSTOS", "GOHOSTARCH"])
  const name = `ra-editor-${system.split("\n").join("-")}`
  const folder = join(platformDir, "web/downloads")
  mkdirSync(folder, { recursive: true })
  await run("go", ["build", "-trimpath", "-o", join(folder, name), "./cmd/ra-editor"], { env: { CGO_ENABLED: "0" }, log: "go-build.log" })
  const sum = createHash("sha256").update(readFileSync(join(folder, name))).digest("hex")
  writeFileSync(join(folder, "SHA256SUMS"), `${sum}  ${name}\n`)
}

/**
 * A base da imagem da sandbox demora e muda pouco: fica no Docker entre as
 * execuções, com o resumo do que a compõe no nome. Ela, o navegador e o editor são as únicas sobras, de propósito.
 */
async function buildSandboxBase(): Promise<string> {
  const certs = readdirSync(join(ROOT, "deploy/certs")).filter((f) => f.endsWith(".crt"))
  const inputs = ["deploy/images/sandbox.Dockerfile", "deploy/images/tmux.conf", ...certs.sort().map((f) => `deploy/certs/${f}`)]
  const hash = createHash("sha256")
  for (const file of inputs) hash.update(file).update(readFileSync(join(ROOT, file)))
  const tag = `${IMAGES}/sandbox-base:${hash.digest("hex").slice(0, 12)}`
  if (await docker(["images", "-q", tag])) return tag
  console.log("  a base da sandbox ainda não existe; a primeira vez leva alguns minutos")
  await docker(["build", "--target", "base", "-t", tag, "-f", "deploy/images/sandbox.Dockerfile", "."], {
    log: "sandbox-base.log",
  })
  return tag
}

/** O navegador das sandboxes, que também fica entre as execuções. */
async function buildBrowser(): Promise<string> {
  const hash = createHash("sha256")
  for (const file of ["browser.Dockerfile", "browser-pack.sh"]) hash.update(readFileSync(join(ROOT, "deploy/images", file)))
  const tag = `${IMAGES}/browser:${hash.digest("hex").slice(0, 12)}`
  if (!(await docker(["images", "-q", tag]))) await docker(["build", "-t", tag, "-f", "deploy/images/browser.Dockerfile", "."], { log: "browser.log" })
  return tag
}

/** O editor no navegador sem o agentd, que também fica entre as execuções. */
async function buildWebEditorBase(): Promise<string> {
  const dockerfile = "deploy/images/web-editor.Dockerfile"
  const parts = readdirSync(join(ROOT, "deploy/images/web-editor")).sort()
  const hash = createHash("sha256")
  for (const file of [dockerfile, ...parts.map((f) => `deploy/images/web-editor/${f}`)]) hash.update(file).update(readFileSync(join(ROOT, file)))
  const tag = `${IMAGES}/web-editor-base:${hash.digest("hex").slice(0, 12)}`
  if (!(await docker(["images", "-q", tag]))) await docker(["build", "--target", "base", "-t", tag, "-f", dockerfile, "."], { log: "web-editor.log" })
  return tag
}

/** Uma imagem só desta execução: a base mais o agentd recém-compilado. */
async function withAgentd(kind: "sandbox" | "web-editor", base: string): Promise<string> {
  const tag = `${IMAGES}/${kind}:${id}`
  const labels = ["--label", `remote-agents.instance=${id}`]
  const file = join(import.meta.dirname, `platform/${kind}.Dockerfile`)
  await docker(["build", "-t", tag, ...labels, "--build-arg", `BASE=${base}`, "-f", file, join(platformDir, "bin")], {
    log: `${kind}.log`,
  })
  return tag
}

/**
 * A base de falhas com que esta execução verifica as imagens. Ela sai com a data de
 * hoje, porque uma antiga não vale.
 */
async function seedVulnerabilities(image: string) {
  const volume = `ra-vulndb-${id}`
  const now = Date.now()
  const at = (days: number) => new Date(now + days * 86_400_000).toISOString()
  const metadata = JSON.stringify({ Version: 2, NextUpdate: at(1), UpdatedAt: at(0), DownloadedAt: at(0) })
  const script = `cd /db && mkdir -p current/db && gzip -dc /seed/trivy.db.gz > current/db/trivy.db && printf %s "$METADATA" > current/db/metadata.json`
  await docker(["volume", "create", "--label", `remote-agents.instance=${id}`, volume])
  await docker([
    "run", "--rm", "--network", "none", "--user", "0:0", "--label", `remote-agents.instance=${id}`, "-e", `METADATA=${metadata}`,
    "-v", `${volume}:/db`, "-v", `${join(import.meta.dirname, "vulndb")}:/seed:ro`, "--entrypoint", "sh", image, "-c", script,
  ])
}

/** Certificado do servidor de código simulado, que só o control plane aceita. */
async function writeCertificate() {
  const [crt, key] = ["scm.crt", "scm.key"].map((f) => join(platformDir, f))
  const subject = ["-subj", "/CN=git.example.com", "-addext", "subjectAltName=DNS:git.example.com,DNS:github.example.com"]
  await run("openssl", ["req", "-x509", "-newkey", "rsa:2048", "-nodes", "-days", "2", ...subject, "-keyout", key, "-out", crt])
  chmodSync(crt, 0o644)
}

function compose(args: string[], options: RunOptions = {}) {
  const command = composeCommand(id, join(platformDir, ".env"), args)
  return docker(command.args, { ...options, env: command.env })
}

async function waitHealthy(url: string) {
  const deadline = Date.now() + 60_000
  while (!interrupted) {
    const ok = await fetch(`${url}/api/healthz`, { signal: AbortSignal.timeout(2000) }).then((r) => r.ok, () => false)
    if (ok) return
    if (Date.now() > deadline) throw new StepError(`a plataforma não respondeu em ${url}`)
    await new Promise((r) => setTimeout(r, 200))
  }
}

// ---------------------------------------------------------------- limpeza

const ownedBy = (label: string, run: string) => ["--filter", `label=${label}=${run}`]
const OWNERS = ["com.docker.compose.project", "remote-agents.instance"]

/** O que ainda existe no Docker com o nome da execução, do que sai antes ao que sai depois. */
async function leftovers(run: string) {
  const list = async (args: string[], labels = OWNERS) => {
    const found = await Promise.all(labels.map((l) => docker([...args, ...ownedBy(l, run)], { protectedStep: true })))
    return lines(found.join("\n"))
  }
  return {
    containers: await list(["ps", "-aq"]),
    networks: await list(["network", "ls", "-q"], OWNERS.slice(0, 1)),
    volumes: await list(["volume", "ls", "-q"]),
    images: await list(["images", "-q", "--no-trunc"], OWNERS.slice(1)),
  }
}

/** A segunda plataforma sai antes: as sandboxes dela usam volumes e imagens da primeira. */
async function removeAll(): Promise<string[]> {
  return [...(await remove(secondPlatform(id))), ...(await remove(id))]
}

/** Apaga tudo da execução; devolve o que resistiu. */
async function remove(run: string): Promise<string[]> {
  const commands = { containers: ["rm", "-fv"], networks: ["network", "rm"], volumes: ["volume", "rm", "-f"], images: ["rmi", "-f"] }
  let left: string[] = []
  let failure: unknown
  // Uma sandbox pode nascer entre a listagem e a queda do control plane: repete.
  for (let attempt = 0; attempt < 5; attempt++) {
    let found: Awaited<ReturnType<typeof leftovers>>
    try {
      found = await leftovers(run)
      failure = undefined
    } catch (err) {
      failure = err
      await new Promise((r) => setTimeout(r, 1000))
      continue
    }
    left = Object.entries(found).flatMap(([kind, ids]) => ids.map((i) => `${kind}: ${i}`))
    if (left.length === 0) return []
    for (const [kind, command] of Object.entries(commands)) {
      const ids = found[kind as keyof typeof found]
      if (ids.length > 0) await docker([...command, ...ids], { protectedStep: true }).catch(() => "")
    }
  }
  return failure ? [...left, `não foi possível listar: ${(failure as Error).message}`] : left
}

function alive(run: string): boolean {
  const pid = Number(run.slice(MACHINE.length + 1).split("-")[0])
  try {
    process.kill(pid, 0)
    return true
  } catch (err) {
    return (err as NodeJS.ErrnoException).code !== "ESRCH"
  }
}

/** Recolhe execuções desta máquina cujo processo morreu sem conseguir limpar. */
async function removeDead() {
  const project = '{{.Label "com.docker.compose.project"}}'
  const found = await Promise.all([
    docker(["ps", "-a", "--format", project]),
    docker(["network", "ls", "--format", project]),
    docker(["volume", "ls", "--format", project]),
    docker(["images", `${IMAGES}/sandbox`, "--format", "{{.Tag}}"]),
    docker(["images", `${IMAGES}/web-editor`, "--format", "{{.Tag}}"]),
  ])
  const dead = lines(found.join("\n")).filter((run) => run.startsWith(`${MACHINE}-`) && !alive(run))
  // De trás para a frente, a segunda plataforma vem antes da primeira.
  for (const run of dead.sort().reverse()) {
    console.log(`  recolhendo a execução interrompida ${run}`)
    await remove(run)
  }
  for (const run of readdirSync(RUNS)) {
    if (run.startsWith(`${MACHINE}-`) && !alive(run)) rmSync(join(RUNS, run, "platform"), { recursive: true, force: true })
  }
}

/** Guarda os logs dos serviços e das sandboxes que ainda existem. */
async function saveLogs() {
  const owners = [id, secondPlatform(id)].flatMap((run) => OWNERS.map((label) => ownedBy(label, run)))
  const listed = await Promise.all(
    owners.map((owner) => docker(["ps", "-a", "--format", "{{.Names}}", ...owner], { protectedStep: true }))
  )
  mkdirSync(join(reportDir, "logs"), { recursive: true })
  for (const name of lines(listed.join("\n"))) {
    const file = `logs/${name.replace(`${id}-`, "")}.log`
    await docker(["logs", "--timestamps", name], { protectedStep: true, log: file })
    if (process.env.GITHUB_ACTIONS) annotate(name, readFileSync(join(reportDir, file), "utf8"))
  }
}

/** Os últimos avisos de um serviço na página da execução: os arquivos dela exigem login. */
function annotate(name: string, log: string) {
  const warnings = lines(log).filter((line) => /level"?[=:]"?(WARN|ERROR)/.test(line))
  if (warnings.length > 0) console.log(`::warning title=${name}::${warnings.slice(-12).join("\n").slice(-3000).replaceAll("%", "%25").replaceAll("\n", "%0A")}`)
}

// ---------------------------------------------------------------- execução

async function main(playwrightArgs: string[]) {
  const [arch, ...engine] = lines(await docker(["version", "-f", "{{.Server.Arch}}{{range .Server.Components}}\n{{.Name}}{{end}}"]))
  // O control plane não alcança o socket do Podman de dentro do container.
  if (engine.some((name) => name.includes("Podman"))) {
    throw new StepError("make e2e precisa do Docker, e DOCKER_HOST ou o contexto atual aponta para o Podman")
  }
  await removeDead()
  const backup = playwrightArgs.includes("backup.config.ts")
  // Só os cenários de tests/plataforma usam o navegador da sandbox e o editor, que são grandes.
  const projects = playwrightArgs.filter((arg) => arg.startsWith("--project="))
  const extras = !backup && (projects.length === 0 || projects.some((arg) => arg !== "--project=geral"))
  // No CI, o cenário @editor roda numa parte só dele: cada uma monta só o que usa.
  const picks = (flag: string) => playwrightArgs[playwrightArgs.indexOf(flag) + 1] === "@editor" && playwrightArgs.includes(flag)
  const withBrowser = extras && !picks("--grep")
  const withEditor = extras && !picks("--grep-invert")
  const [base, browser, editorBase] = await together([
    step("base da sandbox", buildSandboxBase),
    !withBrowser ? Promise.resolve("") : step("navegador das sandboxes", buildBrowser),
    !withEditor ? Promise.resolve("") : step("base do editor no navegador", buildWebEditorBase),
    step("binários", () => buildBinaries(arch)),
    // O build da interface esvazia a pasta: o programa vai depois.
    step("interface", () => buildWeb().then(buildEditor)),
    step("navegador", () => run("pnpm", ["--dir", "e2e", "exec", "playwright", "install", "--only-shell", "chromium"], { log: "navegador.log" })),
    writeCertificate(),
  ])
  const image = await step("imagem da sandbox", () => withAgentd("sandbox", base))
  const webEditor = withEditor ? await step("imagem do editor", () => withAgentd("web-editor", editorBase)) : ""
  await step("base de falhas", () => seedVulnerabilities(image))
  const port = await freePort()
  const url = `http://localhost:${port}`
  const adminPassword = randomBytes(16).toString("hex")
  await writeEnv(join(platformDir, ".env"), {
    ADMIN_EMAIL,
    ADMIN_PASSWORD: adminPassword,
    WEB_PORT: port,
    E2E_DIR: platformDir,
    SANDBOX_IMAGE: image,
    BROWSER_IMAGE: browser,
    WEB_EDITOR_IMAGE: webEditor,
    METRICS_PORT: 9464,
    ...(backup ? {} : ROUTINES),
    LOG_FORMAT: "json",
    LOG_LEVEL: "debug",
  })
  await step("plataforma no ar", async () => {
    await compose(["up", "-d", "--no-build", "--quiet-pull", "--wait", "--wait-timeout", "180"], { log: "compose.log" })
    await waitHealthy(url)
  })
  const env = {
    E2E_URL: url,
    E2E_RUN: id,
    E2E_DIR: platformDir,
    E2E_REPORT: reportDir,
    E2E_ADMIN_EMAIL: ADMIN_EMAIL,
    E2E_ADMIN_PASSWORD: adminPassword,
  }
  try {
    await run("pnpm", ["--dir", "e2e", "exec", "playwright", "test", ...playwrightArgs], { env, show: true })
  } finally {
    if (process.env.E2E_KEEP && !interrupted) {
      console.log(`\nPlataforma no ar em ${url} (${ADMIN_EMAIL} / ${adminPassword}-2). Ctrl+C apaga tudo.`)
      while (!interrupted) await new Promise((r) => setTimeout(r, 200))
    }
  }
}

for (const signal of ["SIGINT", "SIGTERM", "SIGHUP"] as const) {
  process.on(signal, () => {
    if (cleaning) console.log("limpando; aguarde")
    interrupted = true
    stopChildren()
  })
}

mkdirSync(join(platformDir, "bin"), { recursive: true })
mkdirSync(reportDir, { recursive: true })
console.log(`e2e ${id}`)
let failure: unknown
try {
  await main(process.argv.slice(2))
} catch (err) {
  failure = err
}
cleaning = true
if (failure && !interrupted) {
  console.error(`\n${failure instanceof StepError ? failure.message : String((failure as Error).stack)}`)
  await saveLogs().catch((err: Error) => console.error(`logs não guardados: ${err.message}`))
}
let left: string[] = []
try {
  left = await step("limpeza", removeAll)
} finally {
  rmSync(platformDir, { recursive: true, force: true })
}
if (left.length > 0) console.error(`sobrou no Docker:\n  ${left.join("\n  ")}`)
if (failure && !interrupted) console.error(`Traces, prints e logs em ${reportDir}`)
else rmSync(runDir, { recursive: true, force: true })
process.exitCode = interrupted ? 130 : failure || left.length > 0 ? 1 : 0

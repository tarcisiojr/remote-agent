/** O que é preciso para subir uma plataforma descartável com o compose. */
import { execFile } from "node:child_process"
import { appendFileSync, readFileSync } from "node:fs"
import { createServer, type AddressInfo } from "node:net"
import { resolve } from "node:path"
import { promisify } from "node:util"

export const ROOT = resolve(import.meta.dirname, "../..")
/** Variáveis que mudariam a plataforma de teste, além das escritas no .env dela. */
const COMPOSE_VARS = [
  "AGENT_KEY_PREVIOUS", "CP_AGENT_BOOT_TOKEN_TTL", "CP_AGENT_REPEAT_LIMIT", "CP_AGENT_TOKEN_TTL",
  "COMPOSE_FILE", "COMPOSE_PROFILES", "CP_AUTH_MODE", "CP_IDLE_CHECK_INTERVAL", "CP_IDLE_TIMEOUT",
  "CP_LOST_AFTER", "CP_MAX_SANDBOXES_PER_USER",
  "CP_SCAN_DB_REPOSITORY", "CP_SCAN_IMAGE", "CP_SCAN_JAVA_DB_REPOSITORY",
  "CP_WEBHOOK_ALLOWED_CIDRS", "CP_WEBHOOK_PROXY", "CP_MCP_ALLOWED_CIDRS", "CP_MCP_CLIENT_METADATA", "CP_MCP_PROXY", "EGRESS_ALLOWED_CIDRS",
  "LOG_FORMAT", "LOG_LEVEL", "METRICS_PORT", "METRICS_TOKEN"]
const FILES = ["deploy/compose/docker-compose.yml", "e2e/platform/compose.yml", "scripts/backup/compose.yml"]

/** Nome da plataforma em que o teste de backup restaura; o run.ts a apaga junto com a primeira. */
export const secondPlatform = (run: string) => `${run}-b`

/** Uma porta livre nesta máquina. O endereço público precisa dela antes de subir. */
export function freePort(): Promise<number> {
  return new Promise((done, fail) => {
    const server = createServer()
    server.on("error", fail)
    server.listen(0, "127.0.0.1", () => {
      const { port } = server.address() as AddressInfo
      server.close(() => done(port))
    })
  })
}

/** Escreve o .env de uma plataforma: as variáveis dadas e os segredos que faltarem. */
export async function writeEnv(file: string, vars: Record<string, string | number>) {
  const text = Object.entries({ ...vars, E2E_ENV: file }).map(([name, value]) => `${name}=${value}\n`)
  appendFileSync(file, text.join(""), { mode: 0o600 })
  await promisify(execFile)("sh", ["deploy/compose/env.sh", file], { cwd: ROOT })
}

/** Os argumentos do Docker para um comando do compose, e as variáveis a tirar do ambiente. */
export function composeCommand(project: string, envFile: string, args: string[]) {
  const files = FILES.flatMap((file) => ["-f", file])
  // O ambiente da pessoa vale mais que o --env-file: sai dele tudo o que o arquivo define.
  const written = readFileSync(envFile, "utf8").split("\n").filter(Boolean).map((line) => line.split("=")[0])
  return {
    args: ["compose", "-p", project, ...files, "--env-file", envFile, ...args],
    env: Object.fromEntries([...COMPOSE_VARS, ...written].map((name) => [name, undefined])) as Record<string, undefined>,
  }
}

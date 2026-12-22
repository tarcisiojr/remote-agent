/** O acesso de uma sandbox à plataforma, visto de dentro dela. */
import { docker, sandboxResources } from "./docker.ts"

const RELAY = "http://relay:8080"

export async function containerOf(id: string): Promise<string> {
  const { containers } = await sandboxResources(id)
  if (containers.length !== 1) throw new Error(`${id}: ${containers.length} containers`)
  return containers[0]
}

/** O token que o agentd usa agora, como o git o pede. */
export async function tokenOf(id: string): Promise<string> {
  const script = 'agentd credential "$HOME/.remote-agents/agentd.sock" get'
  const answer = await docker("exec", await containerOf(id), "sh", "-c", script)
  return /^password=(.+)$/m.exec(answer)![1]
}

/** A primeira credencial, que fica no ambiente do container. */
export async function firstCredential(id: string): Promise<string> {
  const env = await docker("inspect", "-f", "{{range .Config.Env}}{{println .}}{{end}}", await containerOf(id))
  return /^AGENTD_CREDENTIAL=(.+)$/m.exec(env)![1]
}

const status = async (from: string, ...args: string[]) =>
  Number(await docker("exec", from, "curl", "-s", "--noproxy", "*", "-m", "10", "-o", "/dev/null", "-w", "%{http_code}", ...args))

/** O que o Relay responde a este token, nas ferramentas e no git. */
export async function accessWith(from: string, token: string) {
  const [tools, git] = await Promise.all([
    status(from, "-H", `Authorization: Bearer ${token}`, `${RELAY}/v1/agent/profile`),
    status(from, "-u", `sandbox:${token}`, `${RELAY}/v1/agent/git/git.example.com/acme/api.git/info/refs?service=git-upload-pack`),
  ])
  return { tools, git }
}

/** O que o Relay responde a uma tentativa de renovar com esta credencial. */
export const renewWith = (from: string, credential: string) =>
  status(from, "-H", "Content-Type: application/json", "-d", JSON.stringify({ credential }), `${RELAY}/v1/agent/renew`)

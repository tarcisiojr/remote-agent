/** O acesso de uma sandbox à plataforma, visto de dentro dela. */
import { expect } from "@playwright/test"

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

const inside = async (id: string, ...command: string[]) => docker("exec", await containerOf(id), ...command)

/** O que o proxy de saída responde a esta sandbox: 200 abre o caminho, 403 recusa. */
export async function proxyAnswer(id: string, host: string): Promise<number> {
  // O curl falha quando o proxy recusa: o que interessa é o código.
  const curl = `curl -sk -o /dev/null -m 20 -w '%{http_connect}' https://${host}/ || true`
  return Number(await inside(id, "sh", "-c", curl))
}

/** A explicação que quem está no terminal lê quando o proxy recusa. */
export const refusalText = (id: string, host: string) => inside(id, "curl", "-s", "-m", "20", `http://${host}/`)

const TUNNEL = `
import os, socket, ssl, sys, urllib.parse
proxy = urllib.parse.urlsplit(os.environ["HTTPS_PROXY"])
raw = socket.create_connection((proxy.hostname, proxy.port), 10)
raw.sendall(f"CONNECT {sys.argv[1]}:443 HTTP/1.1\\r\\nHost: {sys.argv[1]}:443\\r\\n\\r\\n".encode())
assert b" 200 " in raw.recv(4096)
conn = ssl._create_unverified_context().wrap_socket(raw, server_hostname=sys.argv[1])
conn.settimeout(80)
open("/tmp/tunel", "w").close()
try:
    conn.recv(1)
except (ConnectionError, ssl.SSLError):
    pass
`

/** Abre uma conexão que fica parada pelo proxy. `closed` diz se alguém já a cortou. */
export async function openTunnel(id: string, host: string): Promise<{ closed: () => boolean }> {
  let closed = false
  let failure: unknown
  inside(id, "python3", "-c", TUNNEL, host).then(
    () => (closed = true),
    (err: unknown) => (failure = err)
  )
  await expect
    .poll(async () => {
      if (failure) throw failure
      return inside(id, "sh", "-c", "test -e /tmp/tunel && echo aberto || true")
    })
    .toContain("aberto")
  return {
    closed: () => {
      if (failure) throw failure
      return closed
    },
  }
}

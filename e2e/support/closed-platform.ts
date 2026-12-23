import { docker } from "./docker.ts"
import { platform } from "./platform.ts"

const NAME = `${platform.run}-fechado`
const CHANGES: Record<string, string> = {
  CP_WEBHOOK_ALLOWED_CIDRS: "",
  CP_MCP_ALLOWED_CIDRS: "",
  CP_INSTANCE_ID: NAME,
  CP_METRICS_ADDR: "",
}

/**
 * Um segundo control plane, igual ao primeiro, mas com um banco vazio e sem
 * nenhuma rede interna liberada para os webhooks. O rótulo do projeto faz o
 * run.ts apagá-lo se o teste não conseguir.
 */
export async function startClosedPlatform(): Promise<{ url: string; stop: () => Promise<void> }> {
  const original = `${platform.run}-controlplane-1`
  const [{ Config }] = JSON.parse(await docker("inspect", original)) as { Config: { Env: string[]; Image: string } }[]
  await docker("exec", `${platform.run}-postgres-1`, "psql", "-U", "ra", "-d", "remote_agents", "-c", "CREATE DATABASE fechado")
  const env = Config.Env.map((line) => {
    const [name, ...value] = line.split("=")
    const changed = name === "CP_DATABASE_URL" ? value.join("=").replace("/remote_agents?", "/fechado?") : CHANGES[name]
    return `${name}=${changed ?? value.join("=")}`
  })
  await docker(
    "run", "-d", "--name", NAME, "--label", `com.docker.compose.project=${platform.run}`, "--user", "0:0",
    "--network", `${platform.run}-platform`, "--volumes-from", original, "-p", "127.0.0.1::8090",
    ...env.flatMap((e) => ["-e", e]), "--entrypoint", "/app", Config.Image
  )
  const address = (await docker("port", NAME, "8090/tcp")).trim().split("\n")[0]
  return {
    url: `http://${address}`,
    stop: async () => {
      await docker("rm", "-f", NAME)
    },
  }
}

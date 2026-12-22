import { execFile } from "node:child_process"
import { promisify } from "node:util"

/** Roda um comando do Docker e devolve a saída. */
export async function docker(...args: string[]): Promise<string> {
  return (await promisify(execFile)("docker", args)).stdout
}

/** O que existe no Docker só por causa da sandbox. */
export async function sandboxResources(id: string) {
  const filter = ["--filter", `label=remote-agents.sandbox=${id}`]
  const [containers, volumes] = await Promise.all([docker("ps", "-aq", ...filter), docker("volume", "ls", "-q", ...filter)])
  const list = (out: string) => out.split("\n").filter(Boolean)
  return { containers: list(containers), volumes: list(volumes) }
}

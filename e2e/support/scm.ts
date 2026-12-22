import { execFile } from "node:child_process"
import { promisify } from "node:util"

import { platform } from "./platform.ts"

export interface ScmWrite {
  method: string
  path: string
  body: Record<string, unknown>
}

/** O que a plataforma escreveu no servidor de código simulado (platform/scm.py). */
export async function receivedByScm(): Promise<ScmWrite[]> {
  // Ele só existe na rede da plataforma: a pergunta sai de dentro do container.
  const curl = ["curl", "-sfk", "--noproxy", "*", "https://127.0.0.1/recebido"]
  const { stdout } = await promisify(execFile)("docker", ["exec", `${platform.run}-scm-1`, ...curl])
  return JSON.parse(stdout) as ScmWrite[]
}

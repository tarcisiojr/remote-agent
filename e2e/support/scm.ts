import { docker } from "./docker.ts"
import { platform } from "./platform.ts"

export interface ScmWrite {
  method: string
  path: string
  body: Record<string, unknown>
}

/** O que a plataforma escreveu no servidor de código simulado (platform/scm.py). */
export async function receivedByScm(run = platform.run): Promise<ScmWrite[]> {
  // Ele só existe na rede da plataforma: a pergunta sai de dentro do container.
  const curl = ["curl", "-sfk", "--noproxy", "*", "https://127.0.0.1/recebido"]
  return JSON.parse(await docker("exec", `${run}-scm-1`, ...curl)) as ScmWrite[]
}

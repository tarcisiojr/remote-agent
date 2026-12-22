import { docker } from "./docker.ts"
import { platform } from "./platform.ts"

export interface ScmWrite {
  method: string
  path: string
  body: Record<string, unknown>
}

/** Uma chamada do git num repositório, e de qual conta era o token. */
export interface GitRead {
  repo: string
  account: string
}

/** O que a plataforma escreveu no servidor de código simulado (platform/scm.py). */
export function receivedByScm(run = platform.run): Promise<ScmWrite[]> {
  return ask(run, "recebido")
}

/** Com que conta o git leu cada repositório do servidor simulado. */
export function readsFromScm(): Promise<GitRead[]> {
  return ask(platform.run, "leituras")
}

async function ask<T>(run: string, path: string): Promise<T> {
  // Ele só existe na rede da plataforma: a pergunta sai de dentro do container.
  const curl = ["curl", "-sfk", "--noproxy", "*", `https://127.0.0.1/${path}`]
  return JSON.parse(await docker("exec", `${run}-scm-1`, ...curl)) as T
}

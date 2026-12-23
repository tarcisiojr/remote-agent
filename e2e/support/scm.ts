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

/** Uma imagem que a plataforma enviou a um projeto, com os primeiros bytes em hexadecimal. */
export interface ScmUpload {
  project: string
  url: string
  start: string
}

export function uploadsToScm(): Promise<ScmUpload[]> {
  return ask(platform.run, "imagens")
}

/** A mensagem do último commit do branch, como chegou ao servidor. */
export async function commitMessage(repo: string, branch: string): Promise<string> {
  const log = ["git", "-C", `/repos/${repo}.git`, "log", "-1", "--format=%B", branch]
  return (await docker("exec", `${platform.run}-scm-1`, ...log)).trim()
}

/** Um arquivo do branch, como chegou ao servidor. */
export function fileIn(repo: string, branch: string, path: string): Promise<string> {
  return docker("exec", `${platform.run}-scm-1`, "git", "-C", `/repos/${repo}.git`, "show", `${branch}:${path}`)
}

/** A descrição do MR que a plataforma abriu para o branch. */
export async function mergeRequestText(branch: string) {
  const mr = (await receivedByScm()).find((r) => r.path.endsWith("/merge_requests") && r.body.source_branch === branch)
  return mr?.body.description
}

/** Um webhook de saída que chegou ao receptor, com o corpo como veio. */
export interface HookDelivery {
  name: string
  headers: Record<string, string>
  body: string
}

/** O que chegou em https://git.example.com/hooks/<name>. */
export async function receivedByHook(name: string): Promise<HookDelivery[]> {
  return (await ask<HookDelivery[]>(platform.run, "entregas")).filter((d) => d.name === name)
}

/** Um pedido que chegou a um servidor MCP simulado (platform/mcp.py). */
export interface McpCall {
  name: string
  method: string
  params: { name?: string; arguments?: Record<string, unknown> }
  headers: Record<string, string>
}

/** Os usos de ferramentas que chegaram em https://git.example.com/mcp/<name>. */
export async function toolCallsTo(name: string): Promise<McpCall[]> {
  return (await ask<McpCall[]>(platform.run, "pedidos-mcp")).filter((c) => c.name === name && c.method === "tools/call")
}

/** Pede ao servidor simulado o que uma pessoa faria nele (platform/quadros.py). */
export function askScm<T>(path: string, data: object): Promise<T> {
  return ask(platform.run, path, ["--data-binary", JSON.stringify(data)])
}

async function ask<T>(run: string, path: string, options: string[] = []): Promise<T> {
  // Ele só existe na rede da plataforma: a pergunta sai de dentro do container.
  const curl = ["curl", "-sfk", "--noproxy", "*", ...options, `https://127.0.0.1/${path}`]
  return JSON.parse(await docker("exec", `${run}-scm-1`, ...curl)) as T
}

/** Envia um commit a um branch do repositório, como outra pessoa faria; um branch novo parte do main. */
export async function pushFile(repo: string, branch: string, file: string, content: string) {
  const script = `
    work=$(mktemp -d) && git clone -q "/repos/$1.git" "$work" && cd "$work"
    git checkout -q "$2" 2>/dev/null || git checkout -q -b "$2"
    echo "$4" > "$3" && git add "$3"
    git -c user.name=Bia -c user.email=bia@example.com commit -qm "feat: mudar $3"
    git push -q origin "$2"
    git rev-parse HEAD
    rm -rf "$work"`
  return (await docker("exec", `${platform.run}-scm-1`, "sh", "-ec", script, "sh", repo, branch, file, content)).trim()
}

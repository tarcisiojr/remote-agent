import type { Agent, AgentInput, AgentPrompt } from "@/lib/api"

/**
 * Separa o comando digitado em argumentos, como o shell: espaços separam, e
 * aspas simples ou duplas juntam. Devolve null com aspas sem fechar.
 *
 *   splitArgs(`acme launch --perfil "dev time"`) // ["acme", "launch", "--perfil", "dev time"]
 */
export function splitArgs(text: string): string[] | null {
  const args: string[] = []
  let current: string | null = null
  let quote: string | null = null
  for (const c of text) {
    if (quote) {
      if (c === quote) quote = null
      else current += c
    } else if (c === '"' || c === "'") {
      quote = c
      current ??= ""
    } else if (/\s/.test(c)) {
      if (current !== null) args.push(current)
      current = null
    } else {
      current = (current ?? "") + c
    }
  }
  if (quote) return null
  if (current !== null) args.push(current)
  return args
}

/**
 * O que há de errado com o comando de login, ou null: ele é opcional, mas usa o
 * mesmo executável do agente, com outras opções.
 */
export function loginError(args: string[] | null, login: string[] | null): string | null {
  if (login === null) return "Feche as aspas."
  if (login.length === 0 || !args?.length) return null
  if (login[0] !== args[0]) return `O login usa o mesmo executável do agente (${args[0]}).`
  if (joinArgs(login) === joinArgs(args)) return "O comando de login precisa ser diferente do comando do agente."
  return null
}

/** Mostra os argumentos como o administrador os digitaria. */
export function joinArgs(args: string[]): string {
  return args.map((a) => (a === "" || /[\s"']/.test(a) ? `"${a.replaceAll('"', "'")}"` : a)).join(" ")
}

/** Identificador sugerido a partir do nome: "Acme Launcher" vira "acme-launcher". */
export function agentSlug(name: string): string {
  return name
    .normalize("NFD")
    .replace(/[\u0300-\u036f]/g, "")
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, "-")
    .replace(/^-+|-+$/g, "")
    .replace(/^[^a-z]+/, "")
    .slice(0, 31)
    .replace(/-+$/, "")
}

/** Itens de uma lista digitada um por linha, ou separados por vírgula ou espaço. */
export function splitList(text: string): string[] {
  return text.split(/[\s,]+/).filter(Boolean)
}

/** O formulário do agente, como o administrador o vê. */
export interface Draft {
  name: string
  id: string
  command: string
  base: string
  prompt: AgentPrompt
  promptFlag: string
  hosts: string
  env: string
  install: string
  installHosts: string
  login: string
  stateEnv: string
}

/** Preenche o formulário com um agente cadastrado, ou vazio. */
export function draftOf(agent?: Agent): Draft {
  return {
    name: agent?.name ?? "",
    id: agent?.id ?? "",
    command: agent ? joinArgs(agent.args) : "",
    base: agent?.base || "none",
    prompt: agent?.prompt ?? "argument",
    promptFlag: agent?.promptFlag ?? "--prompt",
    hosts: agent?.hosts.join("\n") ?? "",
    env: agent?.env.join(", ") ?? "",
    install: agent?.install ?? "",
    installHosts: agent?.installHosts?.join("\n") ?? "",
    login: agent?.login ? joinArgs(agent.login) : "",
    stateEnv: agent?.stateEnv ?? "",
  }
}

/** Converte o formulário no que a API recebe; `login` são os argumentos do comando de login, já separados. */
export function inputOf(d: Draft, args: string[], login: string[] = []): AgentInput {
  return {
    id: d.id,
    name: d.name.trim(),
    args,
    base: d.base === "none" ? "" : (d.base as AgentInput["base"]),
    prompt: d.prompt,
    promptFlag: d.prompt === "option" ? d.promptFlag.trim() : "",
    hosts: splitList(d.hosts),
    env: splitList(d.env),
    install: d.install,
    installHosts: splitList(d.installHosts),
    login,
    stateEnv: d.stateEnv.trim(),
  }
}

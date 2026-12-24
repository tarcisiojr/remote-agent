import type { Page } from "@playwright/test"

import { docker } from "./docker.ts"
import { askScm } from "./scm.ts"

const CONFIG = "/home/dev/.remote-agents/mcp.json"

export interface Entry {
  url: string
  headers: Record<string, string>
}

interface Answer {
  status: number
  text: string
}

export const containerOf = async (id: string) => (await docker("ps", "-q", "--filter", `label=remote-agents.sandbox=${id}`)).trim()

/** Os servidores que os agentes da sandbox têm na configuração. */
export async function configured(id: string): Promise<Record<string, Entry>> {
  const text = await docker("exec", await containerOf(id), "cat", CONFIG)
  return (JSON.parse(text) as { mcpServers: Record<string, Entry> }).mcpServers
}

/** Manda uma mensagem de dentro da sandbox, como um agente com aquela configuração. */
export async function send(id: string, entry: Entry, message: object): Promise<Answer> {
  const headers = { ...entry.headers, "Content-Type": "application/json", Accept: "application/json, text/event-stream" }
  const flags = Object.entries(headers).flatMap(([name, value]) => ["-H", `${name}: ${value}`])
  const curl = ["curl", "-s", "--noproxy", "*", "--max-time", "20", "-w", "\n%{http_code}", ...flags, "-d", JSON.stringify(message), entry.url]
  const lines = (await docker("exec", await containerOf(id), ...curl)).trimEnd().split("\n")
  return { status: Number(lines.pop()), text: lines.join("\n") }
}

export const ask = (id: string, entry: Entry, method: string, params: object = {}) =>
  send(id, entry, { jsonrpc: "2.0", id: 1, method, params })

export const use = (id: string, entry: Entry, tool: string, termo = "x") =>
  ask(id, entry, "tools/call", { name: tool, arguments: { termo } })

/** O que o servidor de login simulado (platform/mcp_login.py) sabe de um servidor MCP. */
interface LoginState {
  /** Quantas autorizações ainda valem. */
  live: number
  /** Todo código, state e token que passou por ele. */
  issued: string[]
  renewals: number
  /** Quantas vezes a plataforma se cadastrou. */
  clients: number
}

export const loginOf = (name: string) => askScm<LoginState>("logins-mcp/situacao", { name })

/** A página em que a pessoa autoriza. Quem a serve é o navegador: o servidor simulado só existe na rede da plataforma. */
export async function serveLogin(page: Page, name: string) {
  await page.route(new RegExp(`^https://git\\.example\\.com/entrar/${name}/autorizar\\?`), async (route) => {
    const { url } = await askScm<{ url: string }>("logins-mcp/autorizar", { page: route.request().url() })
    await route.fulfill({ contentType: "text/html", body: `<a href="${url.replaceAll("&", "&amp;")}">Autorizar</a>` })
  })
}

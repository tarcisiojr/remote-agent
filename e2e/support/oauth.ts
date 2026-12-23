import { randomBytes } from "node:crypto"
import type { Page } from "@playwright/test"

import { platform } from "./platform.ts"
import { askScm } from "./scm.ts"

export const CALLBACK = `${platform.url}/api/auth/connection`
// Quanto vale cada acesso, em segundos: o cenário passa por mais de um.
export const LIFE = 12

/** O que o servidor simulado sabe de uma aplicação (platform/oauth.py). */
interface AppState {
  /** De quem são as autorizações que ainda valem. */
  live: string[]
  /** Todo código, state e token que passou por ela. */
  issued: string[]
  renewals: number
}

export const stateOf = (client: string) => askScm<AppState>("autorizacoes/situacao", { client })

/** Uma aplicação só deste cenário, criada no servidor de código. */
export async function newApp(host: string) {
  const client = `app-${randomBytes(4).toString("hex")}`
  const secret = `segredo-${randomBytes(8).toString("hex")}`
  await askScm("autorizacoes/cadastrar", { client, secret, host, callback: CALLBACK })
  return { client, secret }
}

/** A página do servidor em que a pessoa autoriza. Quem a serve é o navegador: o servidor simulado só existe na rede da plataforma. */
export async function approveAs(page: Page, host: string, username: string) {
  const pattern = new RegExp(`^https://${host.replaceAll(".", "\\.")}/(login/)?oauth/authorize\\?`)
  await page.unroute(pattern)
  await page.route(pattern, async (route) => {
    const { url } = await askScm<{ url: string }>("autorizacoes/autorizar", { page: route.request().url(), username, life: LIFE })
    await route.fulfill({ contentType: "text/html", body: `<a href="${url.replaceAll("&", "&amp;")}">Autorizar</a>` })
  })
}

export const approve = (page: Page) => page.getByRole("link", { name: "Autorizar", exact: true }).click()

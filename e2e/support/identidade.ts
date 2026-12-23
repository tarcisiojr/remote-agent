import { generateKeyPairSync, randomBytes, sign } from "node:crypto"
import type { Page } from "@playwright/test"

import type { Api } from "./api.ts"
import { platform } from "./platform.ts"
import { askScm } from "./scm.ts"

const base64 = (value: object) => Buffer.from(JSON.stringify(value)).toString("base64url")

/** Um provedor de login só deste cenário (platform/identidades.py), já cadastrado na plataforma. */
export async function newLoginProvider(admin: Api, require: { requireAcr?: string[]; requireAmr?: string[] } = {}) {
  const name = `idp-${randomBytes(4).toString("hex")}`
  const url = `https://git.example.com/idp/${name}`
  const [client, secret] = [`client-${name}`, randomBytes(12).toString("hex")]
  const { privateKey, publicKey } = generateKeyPairSync("rsa", { modulusLength: 2048 })
  const key = { ...publicKey.export({ format: "jwk" }), kid: name, use: "sig", alg: "RS256" }
  await askScm("identidades/cadastrar", { name, url, client, secret, key, callback: `${platform.url}/api/auth/callback` })
  const { id } = await admin.send<{ id: string }>("POST", "/api/v1/access/providers", {
    name, kind: "oidc", issuerUrl: url, clientId: client, clientSecret: secret, allowed: [], adminRole: "", enabled: true, ...require,
  })

  // O navegador não alcança o provedor, e o Playwright não intercepta o que vem de um
  // redirecionamento: a página dele é servida no lugar da resposta que mandaria para lá.
  const login = `${platform.url}/api/auth/login?provider=${id}`
  type Claims = { sub: string; email: string; name: string; [field: string]: unknown }
  return {
    id,
    name,
    /**
     * Passa pelo provedor e volta à plataforma, que pode recusar o que ele diz da pessoa.
     * Devolve os escopos que ela pediu a ele.
     */
    async visit(page: Page, claims: Claims) {
      let scopes: string[] = []
      await page.unroute(login)
      await page.route(login, async (route) => {
        const asked = (await route.fetch({ maxRedirects: 0 })).headers().location
        const now = Math.floor(Date.now() / 1000)
        scopes = new URL(asked).searchParams.get("scope")?.split(" ") ?? []
        const nonce = new URL(asked).searchParams.get("nonce")
        const payload = { iss: url, aud: client, iat: now, exp: now + 300, nonce, email_verified: true, ...claims }
        const signed = `${base64({ alg: "RS256", typ: "JWT", kid: name })}.${base64(payload)}`
        const idToken = `${signed}.${sign("sha256", Buffer.from(signed), privateKey).toString("base64url")}`
        const next = await askScm<{ url: string }>("identidades/entrar", { name, page: asked, idToken })
        await route.fulfill({ contentType: "text/html", body: `<a href="${next.url.replaceAll("&", "&amp;")}">Continuar</a>` })
      })
      await page.context().clearCookies()
      await page.goto("/")
      await page.getByRole("button", { name: `Entrar com ${name}` }).click()
      await page.getByRole("link", { name: "Continuar", exact: true }).click()
      return scopes
    },
    /** Entra pela tela de login, com o que o provedor diz da pessoa. */
    async enter(page: Page, claims: Claims) {
      const scopes = await this.visit(page, claims)
      await page.getByRole("button", { name: "Configurações" }).waitFor()
      return scopes
    },
    async remove() {
      await admin.send("DELETE", `/api/v1/access/providers/${id}`)
      await askScm("identidades/apagar", { name })
    },
  }
}

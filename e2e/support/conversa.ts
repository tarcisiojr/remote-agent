import { createHmac, generateKeyPairSync, randomBytes, sign } from "node:crypto"
import { expect } from "@playwright/test"

import { Api } from "./api.ts"
import { platform } from "./platform.ts"
import { askScm } from "./scm.ts"

/** Uma mensagem que a plataforma mandou a um serviço de chat simulado (platform/conversas.py). */
export interface ChatMessage {
  service: string
  channel: string
  thread: string
  text: string
}

const unique = () => randomBytes(5).toString("hex").toUpperCase()

/** O que a plataforma mandou à conversa, na ordem. */
export async function sentTo(channel: string): Promise<ChatMessage[]> {
  return (await askScm<ChatMessage[]>("conversas", {})).filter((m) => m.channel === channel)
}

/** Espera a próxima mensagem da conversa depois das `seen` primeiras. */
export async function nextMessage(channel: string, seen: number): Promise<ChatMessage> {
  await expect.poll(async () => (await sentTo(channel)).length, { message: "chega uma mensagem no chat", timeout: 60_000 }).toBeGreaterThan(seen)
  return (await sentTo(channel))[seen]
}

async function post(path: string, body: string, headers: Record<string, string>): Promise<number> {
  const anonymous = await Api.anonymous()
  try {
    const response = await anonymous.http.post(path, { data: Buffer.from(body), headers: { "Content-Type": "application/json", ...headers } })
    return response.status()
  } finally {
    await anonymous.close()
  }
}

/** Um app do Slack só deste cenário, com os segredos dele. */
export function newSlackApp() {
  const team = `T${unique()}`
  const signingSecret = randomBytes(16).toString("hex")
  return {
    botToken: `xoxb-${team}`,
    signingSecret,
    /** Uma conta da organização e a conversa direta dela com o app. */
    account: () => ({ user: `U${unique()}`, channel: `D${unique()}` }),
    /** O Slack entrega à plataforma o que a pessoa escreveu. Devolve o código da resposta. */
    async say(
      from: { user: string; channel: string },
      text: string,
      { thread, event = `Ev${unique()}`, secret = signingSecret }: { thread?: string; event?: string; secret?: string } = {}
    ) {
      const ts = `17${String(randomBytes(4).readUInt32BE()).padStart(10, "0").slice(0, 8)}.000100`
      const body = JSON.stringify({
        type: "event_callback",
        team_id: team,
        event_id: event,
        event: { type: "message", channel_type: "im", text, ts, ...from, ...(thread && { thread_ts: thread }) },
      })
      const stamp = String(Math.floor(Date.now() / 1000))
      const signature = createHmac("sha256", secret).update(`v0:${stamp}:${body}`).digest("hex")
      return post("/api/hooks/chat/slack", body, { "X-Slack-Request-Timestamp": stamp, "X-Slack-Signature": `v0=${signature}` })
    },
  }
}

const base64 = (value: object) => Buffer.from(JSON.stringify(value)).toString("base64url")

/** Um app do Google Chat só deste cenário: a conta de serviço dele e a chave com que o Google assina. */
export async function newGoogleChatApp() {
  const id = unique().toLowerCase()
  const google = generateKeyPairSync("rsa", { modulusLength: 2048 })
  await askScm("conversas/chave", { ...google.publicKey.export({ format: "jwk" }), kid: id, use: "sig", alg: "RS256" })
  const account = generateKeyPairSync("rsa", { modulusLength: 2048 })
  return {
    serviceAccount: JSON.stringify({
      type: "service_account",
      client_email: `agentes-${id}@acme.example.com`,
      private_key: account.privateKey.export({ type: "pkcs8", format: "pem" }),
    }),
    account: () => ({ user: `users/${randomBytes(6).readUIntBE(0, 6)}`, space: `spaces/${unique()}` }),
    async say(from: { user: string; space: string }, text: string, { audience }: { audience?: string } = {}) {
      const now = Math.floor(Date.now() / 1000)
      const claims = {
        iss: "https://accounts.google.com",
        aud: audience ?? `${platform.url}/api/hooks/chat/google-chat`,
        email: "chat@system.gserviceaccount.com",
        email_verified: true,
        iat: now,
        exp: now + 300,
      }
      const signed = `${base64({ alg: "RS256", typ: "JWT", kid: id })}.${base64(claims)}`
      const token = `${signed}.${sign("sha256", Buffer.from(signed), google.privateKey).toString("base64url")}`
      const body = JSON.stringify({
        type: "MESSAGE",
        space: { name: from.space, type: "DM", singleUserBotDm: true },
        message: {
          name: `${from.space}/messages/${unique()}`,
          text,
          sender: { name: from.user, displayName: "Ana", type: "HUMAN" },
          thread: { name: `${from.space}/threads/${unique()}` },
        },
      })
      return post("/api/hooks/chat/google-chat", body, { Authorization: `Bearer ${token}` })
    },
  }
}

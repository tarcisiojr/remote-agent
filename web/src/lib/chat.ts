import type { ChatChannel, ChatServiceId } from "./api/types"
import { formatRelative } from "./session-status"

/** Um segredo que o serviço dá a quem administra. */
export interface ChatSecret {
  name: string
  label: string
  help: string
  /** Um arquivo inteiro, que não cabe numa linha. */
  long?: boolean
}

export interface ChatSetup {
  secrets: ChatSecret[]
  /** O que fazer no serviço, na ordem. */
  before: string
  after: string
}

/** O que cada serviço pede para ligar o canal. */
export const CHAT_SETUP: Record<ChatServiceId, ChatSetup> = {
  slack: {
    before:
      "Crie um app na sua organização do Slack, com as permissões chat:write e im:history, ligue a aba Messages em App Home e instale-o.",
    after:
      "Em Event Subscriptions, cadastre este endereço e assine o evento message.im. O Slack só aceita o endereço com o canal ligado aqui.",
    secrets: [
      {
        name: "signingSecret",
        label: "Signing Secret",
        help: "Em Basic Information. Prova que o pedido veio do Slack.",
      },
      { name: "botToken", label: "Token do bot", help: "Em OAuth & Permissions. Começa com xoxb-." },
    ],
  },
  "google-chat": {
    before:
      "Num projeto do Google Cloud, ligue a API do Google Chat, crie uma conta de serviço sem papéis e gere uma chave JSON dela.",
    after:
      "Na configuração da API do Google Chat, ligue as mensagens diretas, escolha HTTP endpoint URL com este endereço e, em Authentication Audience, HTTP endpoint URL. O app não pode ser um complemento do Workspace.",
    secrets: [
      {
        name: "serviceAccount",
        label: "Chave da conta de serviço",
        help: "O conteúdo do arquivo JSON inteiro.",
        long: true,
      },
    ],
  },
}

export type ChatHealth = "off" | "paused" | "failing" | "waiting" | "ok"

/** Como o canal vai, para quem administra. */
export function chatHealth(c: ChatChannel, now = new Date()): { health: ChatHealth; text: string; help?: string } {
  if (!c.configured) return { health: "off", text: "Não configurado" }
  if (!c.enabled) {
    return { health: "paused", text: "Desligado", help: "Nada entra nem sai. As contas ligadas continuam guardadas." }
  }
  if (c.failedAt && (!c.sentAt || c.failedAt > c.sentAt)) {
    return { health: "failing", text: "Falhando", help: `${formatRelative(new Date(c.failedAt), now)}: ${c.failure}.` }
  }
  if (!c.receivedAt) {
    return {
      health: "waiting",
      text: "Nenhuma mensagem recebida",
      help: `Cadastre o endereço no ${c.name} e mande um oi ao app.`,
    }
  }
  const sent = c.sentAt ? `, última enviada ${formatRelative(new Date(c.sentAt), now)}` : ""
  return {
    health: "ok",
    text: "Funcionando",
    help: `Última mensagem recebida ${formatRelative(new Date(c.receivedAt), now)}${sent}.`,
  }
}

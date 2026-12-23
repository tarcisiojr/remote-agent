import type { Me, Webhook, WebhookDelivery, WebhookScope } from "./api"
import { allows } from "./permissions"

/** O evento que só um webhook da organização recebe. */
export const AUDIT_EVENT = "audit.recorded"

interface EventGroup {
  label: string
  events: { type: string; label: string }[]
  /** Só aparece no webhook de toda a organização. */
  organization?: boolean
}

/** Os eventos em linguagem comum, por assunto. */
export const EVENT_GROUPS: EventGroup[] = [
  {
    label: "Tarefas",
    events: [
      { type: "task.started", label: "Uma tarefa começou" },
      { type: "task.waiting", label: "Uma tarefa ficou à espera" },
      { type: "task.completed", label: "Uma tarefa terminou" },
      { type: "task.failed", label: "Uma tarefa falhou" },
      { type: "task.canceled", label: "Uma tarefa saiu da fila sem começar" },
    ],
  },
  {
    label: "Sandboxes",
    events: [
      { type: "sandbox.created", label: "Uma sandbox foi criada" },
      { type: "sandbox.ready", label: "Uma sandbox ficou pronta" },
      { type: "sandbox.suspended", label: "Uma sandbox foi suspensa" },
      { type: "sandbox.expiring", label: "Uma sandbox será apagada" },
      { type: "sandbox.deleted", label: "Uma sandbox foi apagada" },
      { type: "sandbox.failed", label: "Uma sandbox falhou" },
    ],
  },
  {
    label: "Sessões e código",
    events: [
      { type: "session.waiting", label: "Um agente espera a pessoa" },
      { type: "change.opened", label: "Um MR ou PR foi aberto" },
    ],
  },
  {
    label: "Blueprints",
    events: [
      { type: "blueprint.updated", label: "Uma versão testada passou a valer" },
      { type: "blueprint.update_failed", label: "Uma versão não passou na manutenção" },
    ],
  },
  {
    label: "Auditoria",
    events: [{ type: AUDIT_EVENT, label: "Uma ação entrou na auditoria" }],
    organization: true,
  },
]
const EVENTS = EVENT_GROUPS.flatMap((g) => g.events)

/** O evento em palavras; um que a interface não conhece aparece pelo nome. */
export function eventLabel(type: string): string {
  if (type === "ping") return "Teste"
  return EVENTS.find((e) => e.type === type)?.label ?? type
}

/** Os grupos que um webhook deste alcance pode receber. */
export const eventGroups = (scope: string) => EVENT_GROUPS.filter((g) => !g.organization || scope === "organization")

/** `scope` diz quais eventos existem para o webhook. */
export function eventCount(events: string[], scope: string): string {
  if (events.length === eventGroups(scope).flatMap((g) => g.events).length) return "todos os eventos"
  return events.length === 1 ? eventLabel(events[0]) : `${events.length} eventos`
}

export interface ScopeOption {
  value: string
  label: string
  scope: WebhookScope
  teamId?: string
}

/** De quem a pessoa pode receber eventos. */
export function scopeOptions(me: Pick<Me, "can" | "teams">): ScopeOption[] {
  return [
    { value: "personal", label: "Meus recursos", scope: "personal" },
    ...me.teams
      .filter((t) => allows(t, "team:webhooks"))
      .map((t) => ({ value: `team:${t.id}`, label: `Time ${t.name}`, scope: "team" as const, teamId: t.id })),
    ...(allows(me, "webhooks:manage")
      ? [{ value: "organization", label: "Toda a organização", scope: "organization" as const }]
      : []),
  ]
}

/** De quem são os eventos. O administrador vê webhooks de times de que não participa, sem o nome. */
export function scopeLabel(hook: Pick<Webhook, "scope" | "teamId">, me: Pick<Me, "teams">): string {
  if (hook.scope === "personal") return "recursos do dono"
  if (hook.scope === "organization") return "toda a organização"
  if (!hook.teamId) return "time apagado"
  const team = me.teams.find((t) => t.id === hook.teamId)
  return team ? `time ${team.name}` : "um time"
}

export type WebhookHealth = "ok" | "new" | "failing" | "stopped" | "paused" | "blocked"

const BLOCKED: Record<NonNullable<Webhook["blocked"]>, { text: string; help: string }> = {
  policy: {
    text: "parado pela organização",
    help: "A organização desligou os webhooks. O que acontece agora não é enviado nem guardado.",
  },
  host: { text: "destino não aceito", help: "A organização não aceita mais este destino. Troque o endereço." },
  access: { text: "sem acesso", help: "Quem criou este webhook perdeu o acesso ao que ele acompanha." },
  team: { text: "parado pelo time", help: "O time não deixa sair o que é dele. Um administrador muda isso em Times." },
}

/** Como o webhook está: o estado, em poucas palavras, e o que fazer. */
export function webhookHealth(hook: Webhook): { health: WebhookHealth; text: string; help?: string } {
  if (hook.state === "failed") {
    return {
      health: "stopped",
      text: "desligado por falhas",
      help:
        "O destino falhou por dias seguidos. Corrija-o e ligue de novo; os eventos desse intervalo não são enviados" +
        (hook.events.includes(AUDIT_EVENT) ? ", menos os da auditoria que já esperavam, por até 72 horas." : "."),
    }
  }
  if (hook.state === "gone") {
    return { health: "stopped", text: "recusado pelo destino", help: "O destino respondeu 410: não quer mais eventos." }
  }
  if (hook.state === "paused")
    return { health: "paused", text: "pausado", help: "O que acontece agora não é enviado nem guardado." }
  if (hook.blocked) return { health: "blocked", ...BLOCKED[hook.blocked] }
  if (hook.failingSince) {
    return {
      health: "failing",
      text: "falhando",
      help: `As últimas entregas falharam. A plataforma tenta de novo por ${
        hook.events.includes(AUDIT_EVENT) ? "24 horas, e os registros da auditoria por 72" : "24 horas"
      }; veja o motivo no histórico.`,
    }
  }
  return hook.lastDeliveredAt ? { health: "ok", text: "entregando" } : { health: "new", text: "nada enviado ainda" }
}

const MOMENT = new Intl.DateTimeFormat("pt-BR", { dateStyle: "short", timeStyle: "short" })
const GAP_SHOWN = 30 * 86_400_000

/** O que faltou da auditoria no destino. `text` só vem enquanto merece estar na linha do webhook. */
export function auditGap(
  hook: Pick<Webhook, "auditGap" | "events">,
  now = Date.now()
): { text?: string; help: string } | null {
  if (!hook.auditGap) return null
  const { since, until } = hook.auditGap
  const from = MOMENT.format(new Date(since))
  // Quem tirou a auditoria do webhook de propósito não convive com o alerta para sempre.
  const last = until ?? (hook.events.includes(AUDIT_EVENT) ? undefined : since)
  const recent = !last || now - Date.parse(last) < GAP_SHOWN
  if (!until) {
    return {
      text: recent ? `sem a auditoria desde ${from}` : undefined,
      help: `O destino não recebe a auditoria desde ${from}. Quando voltar, ele recebe um registro com o período que faltou.`,
    }
  }
  const to = MOMENT.format(new Date(until))
  const period = from === to ? `em ${from}` : `de ${from} a ${to}`
  return {
    text: recent ? `faltam registros ${period}` : undefined,
    help: `Podem faltar no destino registros da auditoria ${period}. Baixe o período em Auditoria → Exportar.`,
  }
}

const ERRORS: Record<NonNullable<WebhookDelivery["error"]>, string> = {
  address: "O endereço não existe ou não é permitido",
  no_answer: "O destino não respondeu a tempo",
  tls: "O certificado do destino não é válido",
  rejected: "O destino recusou",
  platform: "Falha da plataforma, que tenta de novo",
}

/** O que houve na última tentativa. */
export function deliveryOutcome(d: WebhookDelivery): string {
  const reason = d.error && ERRORS[d.error]
  return [
    d.statusCode ? `${reason ?? "Resposta"} (${d.statusCode})` : reason,
    d.durationMs !== undefined && `${d.durationMs} ms`,
    d.attempts > 1 && `${d.attempts} tentativas`,
  ]
    .filter(Boolean)
    .join(" · ")
}

/** O corpo enviado, legível; o que não for JSON aparece como está. */
export function prettyBody(body: string): string {
  try {
    return JSON.stringify(JSON.parse(body), null, 2)
  } catch {
    return body
  }
}

/** A lista de destinos digitada, um por linha ou separados por vírgula. */
export function parseHosts(text: string): string[] {
  return [
    ...new Set(
      text
        .toLowerCase()
        .split(/[\s,]+/)
        .filter(Boolean)
    ),
  ]
}

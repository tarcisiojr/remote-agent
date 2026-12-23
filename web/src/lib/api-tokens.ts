import type { ApiToken, ApiTokenPolicy, Me } from "./api"
import { allows } from "./permissions"

/** O que um token faz com um recurso; alterar inclui ver. */
export type ScopeLevel = "none" | "read" | "write"

export interface ScopeResource {
  id: string
  label: string
  /** O que muda na prática com o nível mais alto. */
  hint: string
  /** Níveis além de ver; alguns recursos só se leem. */
  writable: boolean
  /** O nome do acesso, quando não é "Ver". */
  verb?: string
}

const AGENTS: ScopeResource[] = [
  {
    id: "sandboxes",
    label: "Sandboxes",
    hint: "Criar, suspender e apagar, abrir sessões, MRs e PRs. Só ver não mostra o que está na tela das sessões.",
    writable: true,
  },
  { id: "tasks", label: "Tarefas", hint: "Acompanhar o que os gatilhos e agendamentos abriram.", writable: false },
  {
    id: "triggers",
    label: "Gatilhos",
    hint: "Criar, mudar e apagar. O secret do webhook fica de fora.",
    writable: true,
  },
  { id: "schedules", label: "Tarefas agendadas", hint: "Criar, mudar, executar e apagar.", writable: true },
  { id: "blueprints", label: "Blueprints", hint: "Editar, duplicar e apagar.", writable: true },
  { id: "memories", label: "Memória", hint: "Criar, editar e apagar notas.", writable: true },
  {
    id: "profile",
    label: "Seu perfil",
    hint: "Criar, editar e apagar as suas instruções e skills, que todo agente seu segue.",
    writable: true,
  },
]
const AUDIT: ScopeResource = {
  id: "audit",
  label: "Auditoria",
  hint: "Ler o que as pessoas e os agentes fizeram.",
  writable: false,
}
/** O escopo que baixa a auditoria inteira, à parte do que a lê na tela. */
const EXPORT_SCOPE = "audit:export"
const AUDIT_EXPORT: ScopeResource = {
  id: EXPORT_SCOPE,
  label: "Exportar a auditoria",
  hint: "Baixar em arquivo tudo o que as pessoas e os agentes fizeram, de qualquer período.",
  writable: false,
  verb: "Exportar",
}
const USAGE: ScopeResource = {
  id: "usage",
  label: "Uso",
  hint: "Ler o seu uso e, se você pode vê-los, o do time e o da organização.",
  writable: false,
}

/** Recursos que servem a esta pessoa: o token nunca pode mais do que ela. */
export function scopeResources(me: Pick<Me, "can">): ScopeResource[] {
  return [
    ...(allows(me, "agents:use") ? AGENTS : []),
    ...(allows(me, "audit:read") ? [AUDIT] : []),
    ...(allows(me, EXPORT_SCOPE) ? [AUDIT_EXPORT] : []),
    USAGE,
  ]
}

/** Os escopos da API para os níveis escolhidos. */
export function toScopes(levels: Record<string, ScopeLevel>): string[] {
  return Object.entries(levels).flatMap(([id, level]) =>
    level === "none" ? [] : [id === EXPORT_SCOPE ? id : `${id}:${level}`]
  )
}

/** Os escopos em palavras: "ver e alterar sandboxes, ver tarefas". */
export function describeScopes(scopes: string[]): string {
  const levels = new Map<string, string>()
  for (const scope of scopes.filter((s) => s !== EXPORT_SCOPE)) {
    const [id, level] = scope.split(":")
    if (levels.get(id) !== "write") levels.set(id, level)
  }
  const label = (id: string) => [...AGENTS, AUDIT, USAGE].find((r) => r.id === id)?.label.toLowerCase() ?? id
  const list = (level: string) => [...levels].filter(([, l]) => l === level).map(([id]) => label(id))
  const parts = [
    { verb: "ver e alterar", what: list("write") },
    { verb: "ver", what: list("read") },
  ]
  return [
    ...parts.filter((p) => p.what.length > 0).map((p) => `${p.verb} ${p.what.join(", ")}`),
    ...(scopes.includes(EXPORT_SCOPE) ? ["exportar a auditoria"] : []),
  ].join("; ")
}

const VALIDITIES = [7, 30, 60, 90, 180, 365]

/** Validades que a organização aceita, com a maior delas sempre entre as opções. */
export function validityOptions(policy: ApiTokenPolicy): { value: string; label: string }[] {
  const days = [...VALIDITIES.filter((d) => d < policy.maxDays), policy.maxDays]
  return days.map((d) => ({ value: String(d), label: d === 1 ? "1 dia" : `${d} dias` }))
}

const DAY = 86_400_000
const DATE = new Intl.DateTimeFormat("pt-BR", { dateStyle: "short" })
const SOON_DAYS = 7

export interface TokenExpiry {
  state: "valid" | "soon" | "expired"
  text: string
}

/** Até quando o token vale, em palavras. */
export function tokenExpiry(token: Pick<ApiToken, "expiresAt" | "expired">, now = Date.now()): TokenExpiry {
  const at = new Date(token.expiresAt)
  const left = at.getTime() - now
  if (token.expired || left <= 0) return { state: "expired", text: `venceu em ${DATE.format(at)}` }
  if (left > SOON_DAYS * DAY) return { state: "valid", text: `vale até ${DATE.format(at)}` }
  const days = Math.floor(left / DAY)
  return {
    state: "soon",
    text: days === 0 ? "vence em menos de um dia" : `vence em ${days} ${days === 1 ? "dia" : "dias"}`,
  }
}

/** O último uso. A plataforma o grava com minutos de folga, então a data basta. */
export function lastUse(token: Pick<ApiToken, "lastUsedAt">): string {
  return token.lastUsedAt ? `usado em ${DATE.format(new Date(token.lastUsedAt))}` : "nunca usado"
}

import type {
  Agent,
  ApiToken,
  Connection,
  LoginProvider,
  LoginProviderInput,
  Memory,
  Playbook,
  PlaybookChoice,
  ProfileItem,
  Schedule,
  ScheduleInput,
  Trigger,
  Webhook,
} from "@/lib/api/types"
import type { ScopeLevel, ScopeResource } from "@/lib/api-tokens"
import { copyName, copySlug } from "@/lib/copy-name"
import { fillPlaybook, workOf } from "@/lib/playbooks"
import { renameSkill } from "@/lib/profiles"
import { isTool, type ToolSource } from "@/lib/trigger-source"
import { draftOf, type Draft } from "../agent-form"

// De um cadastro para o rascunho da cópia dele. Cada função lista o que copia:
// um campo novo não entra sozinho, e nenhum segredo passa por aqui.

/** O que a pessoa que copia pode usar na cópia. */
export interface CopyContext {
  meId: string
  /** Times em que ela pode pôr o que cria. */
  shareTeams: string[]
}

const names = (list: { name: string }[]) => list.map((o) => o.name)
const sharedTeam = (teamId: string | undefined, ctx: CopyContext) =>
  teamId && ctx.shareTeams.includes(teamId) ? teamId : ""
/** A conta de código é do dono: ao copiar o de um colega, a pessoa usa a dela. */
const ownAccount = (s: { ownerId?: string; connectionId?: string }, ctx: CopyContext) =>
  s.ownerId === ctx.meId ? (s.connectionId ?? "") : ""

/** Nasce sem homologação. Um agente da plataforma vira um cadastrado que tem ele por base. */
export function agentCopy(agent: Agent, all: Agent[]): Draft {
  const from = draftOf(agent)
  return {
    name: copyName(agent.name, names(all), 60),
    id: copySlug(
      agent.id,
      all.map((a) => a.id),
      31
    ),
    command: from.command,
    base: agent.custom ? from.base : agent.id,
    prompt: from.prompt,
    promptFlag: from.promptFlag,
    hosts: from.hosts,
    env: from.env, // só os nomes: o valor é de cada pessoa
    install: from.install,
    installHosts: from.installHosts,
    login: from.login,
    stateEnv: from.stateEnv,
  }
}

/** Nasce pausado: duas tarefas iguais fariam o mesmo trabalho em dobro. */
export function scheduleCopy(s: Schedule, all: Schedule[], ctx: CopyContext): ScheduleInput {
  return {
    name: copyName(s.name, names(all), 80),
    repoUrl: s.repoUrl,
    blueprint: s.blueprint,
    agent: s.agent ?? "",
    permissionMode: s.permissionMode,
    ...workOf(s),
    cron: s.cron,
    timeZone: s.timeZone,
    paused: true,
    connectionId: ownAccount(s, ctx),
    teamId: sharedTeam(s.teamId, ctx),
  }
}

/** O rascunho da cópia, com ou sem o playbook do original. */
export interface CopiedWork<T> {
  draft: T
  /** O nome do playbook que não vale na cópia: o rascunho traz o texto dele. */
  detached?: string
}

/**
 * Solta o texto pronto quando o servidor recusaria o playbook na cópia: apagado, de
 * outra pessoa ou time, ou numa versão que já não está guardada.
 */
export async function detachWork<T extends Pick<ScheduleInput, "instructions" | "playbook" | "teamId">>(
  draft: T,
  original: { instructions: string; content?: Playbook },
  render: (id: string, req: { version: number; values: Record<string, string>; teamId: string }) => Promise<unknown>
): Promise<CopiedWork<T>> {
  const { playbook } = draft
  const { content } = original
  if (!playbook || !content) return { draft }
  const event = playbook.event
  // O que vem do evento ainda não existe: qualquer texto serve para a conferência.
  const values = { ...playbook.values, ...Object.fromEntries(Object.keys(event).map((key) => [key, "x"])) }
  try {
    await render(playbook.id, { version: playbook.version, values, teamId: draft.teamId ?? "" })
    return { draft }
  } catch (err) {
    const { status } = err as { status?: number }
    if (status !== 404 && status !== 422) return { draft } // não deu para saber: criar dirá
    const instructions =
      Object.keys(event).length > 0 ? fillPlaybook(content, playbook.values, event) : original.instructions
    return { draft: { ...draft, playbook: undefined, instructions }, detached: content.name }
  }
}

export interface TriggerDraft extends Pick<
  Trigger,
  | "name"
  | "repoUrl"
  | "label"
  | "blueprint"
  | "agent"
  | "permissionMode"
  | "instructions"
  | "listen"
  | "mention"
  | "review"
  | "fix"
  | "waitDays"
  | "prints"
> {
  source: ToolSource | "repo"
  playbook?: PlaybookChoice
  allowedUsers: string[]
  connectionId: string
  teamId: string
}

/** Sem o endereço, o token e as sandboxes de reserva, que trabalhariam antes de a pessoa pedir. */
export function triggerCopy(t: Trigger, all: Trigger[], ctx: CopyContext): TriggerDraft {
  const tool = isTool(t.provider)
  return {
    source: isTool(t.provider) ? t.provider : "repo",
    name: tool ? copyName(t.name, names(all), 80) : "",
    repoUrl: t.repoUrl,
    label: t.label,
    blueprint: t.blueprint,
    agent: t.agent ?? "",
    permissionMode: t.permissionMode,
    // Quem o colega liberou passaria a usar a conta de quem copia.
    allowedUsers: t.ownerId === ctx.meId ? [...t.allowedUsers] : [],
    ...workOf(t),
    listen: t.listen,
    mention: t.mention,
    review: t.review,
    fix: t.fix,
    waitDays: t.waitDays,
    prints: t.prints,
    connectionId: ownAccount(t, ctx),
    teamId: sharedTeam(t.teamId, ctx),
  }
}

export interface WebhookDraft {
  name: string
  url: string
  /** O valor em `scopeOptions`. */
  scope: string
  events: string[]
}

/** Sem o segredo: a cópia ganha o dela. */
export function webhookCopy(w: Webhook, all: Webhook[]): WebhookDraft {
  return {
    name: copyName(w.name, names(all), 60),
    url: w.url ?? "",
    scope: w.scope === "team" ? `team:${w.teamId}` : w.scope,
    events: [...w.events],
  }
}

export interface NoteDraft {
  title: string
  summary: string
  content: string
  repoUrl: string
  teamId: string
}

export function noteCopy(note: Memory, all: Memory[], ctx: CopyContext): NoteDraft {
  return {
    title: copyName(
      note.title,
      all.map((o) => o.title),
      80
    ),
    summary: note.summary,
    content: note.content ?? "",
    repoUrl: note.repo && `https://${note.repo}`,
    teamId: sharedTeam(note.teamId, ctx),
  }
}

/** Sem o client secret, e desligado até a pessoa conferir quem entra. */
export function providerCopy(p: LoginProvider, all: LoginProvider[]): LoginProviderInput {
  return {
    name: copyName(p.name, names(all), 60),
    kind: p.kind,
    issuerUrl: p.issuerUrl,
    clientId: p.clientId,
    allowed: [...p.allowed],
    adminRole: p.adminRole,
    requireAcr: [...p.requireAcr],
    requireAmr: [...p.requireAmr],
    enabled: false,
  }
}

export type ConnectionDraft = Pick<Connection, "provider" | "name" | "baseUrl" | "repositories">

/**
 * Sem o token, os grupos em que é a preferida e o padrão: duas contas
 * preferidas no mesmo grupo deixariam a plataforma sem saber qual usar.
 */
export function connectionCopy(c: Connection, all: Connection[]): ConnectionDraft {
  return {
    provider: c.provider,
    name: copyName(c.name, names(all), 80),
    baseUrl: c.baseUrl,
    repositories: { all: c.repositories.all, only: [...c.repositories.only] },
  }
}

export interface TokenDraft {
  name: string
  levels: Record<string, ScopeLevel>
}

/** Só o que a pessoa ainda pode dar; a validade ela escolhe de novo. */
export function tokenCopy(t: ApiToken, all: ApiToken[], resources: ScopeResource[]): TokenDraft {
  const levels: Record<string, ScopeLevel> = {}
  for (const { id, writable } of resources) {
    if (writable && t.scopes.includes(`${id}:write`)) levels[id] = "write"
    else if (t.scopes.includes(`${id}:read`) || t.scopes.includes(id)) levels[id] = "read"
  }
  return { name: copyName(t.name, names(all), 60), levels }
}

/** Sem a contagem de usos, que é da original. */
export function playbookCopy(p: Playbook, all: ProfileItem[]): Playbook {
  return { ...p, name: copyName(p.name, names(all), 80), fields: p.fields.map((f) => ({ ...f })) }
}

/** Os arquivos com outro nome no SKILL.md: com o mesmo, salvar gravaria uma versão nova da original. */
export function skillCopy(skill: ProfileItem, all: ProfileItem[]): Record<string, string> {
  return renameSkill(skill.files ?? {}, copySlug(skill.name, names(all), 64))
}

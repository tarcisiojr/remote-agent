import type { Lifecycle, PromptState, SandboxInfo, SandboxLoss, SandboxState, SessionMode } from "@/lib/api"
import { allows } from "@/lib/permissions"
import { toAlertView, withSuggestions, type SessionAlertView } from "@/lib/session-alert"
import { hasUnseenOutput, sessionKey, sessionStatus, type SessionStatus } from "@/lib/session-status"

/** Sessão pronta para exibição: status calculado e marca de saída não vista. */
export interface SessionView {
  key: string
  sandboxId: string
  /** Como reconhecer a sandbox: veja sandboxLabel. */
  sandboxLabel: string
  name: string
  /** Nome exibido: o assunto informado pelo agente ou o nome da sessão. */
  label: string
  background: boolean
  lastActivity: Date
  status: SessionStatus
  preview: string[]
  attached: number
  unseen: boolean
  /** Por que a sessão precisa da pessoa, se precisa. */
  alert?: SessionAlertView
  /** Se a pessoa ou uma automação a abriu; ausente, não se sabe. */
  mode?: SessionMode
  /** O que o agente faria com um texto agora; ausente, não se sabe. */
  input?: PromptState
  /** Quantas sugestões de quem acompanha esperam resposta. */
  suggestions?: number
  /** A pessoa está gravando a sessão. */
  recording: boolean
}

/** Sandbox com suas sessões já preparadas para exibição. */
export interface SandboxView {
  id: string
  title: string
  label: string
  version?: string
  state: SandboxState
  /** O agentd está conectado ao Relay (terminal e sessões disponíveis). */
  connected: boolean
  blueprint?: string
  repoUrl?: string
  branch?: string
  /** Envia o trabalho não commitado ao repositório ao parar. */
  saveWip: boolean
  /** Conta de código que ela usa; só o dono sabe. */
  connectionId?: string
  lastError?: string
  /** O que se perdeu, se o ambiente dela foi removido por fora. */
  loss?: SandboxLoss
  /** Vazia quando a pessoa vê a sandbox sem poder abri-la. */
  sessions: SessionView[]
  /** Dono da sandbox; ausente quando a API não informa. */
  ownerId?: string
  ownerName?: string
  teamId?: string
  /** De que time veio o workspace, se foi de um. */
  originTeam?: string
  accountTeam?: string
  /** O que a pessoa pode fazer nela. */
  can: string[]
  /** Portas abertas, que o dono abre no navegador. */
  ports: number[]
  /** Tamanho escolhido; vazio, o do blueprint. */
  size?: string
  /** A limpeza não a apaga. */
  pinned?: boolean
  /** Quando e por que a plataforma vai suspendê-la ou apagá-la. */
  lifecycle?: Lifecycle
}

/** Uma sandbox aceita sessões quando está rodando, o agentd conectou e a pessoa pode abri-la. */
export function canOpenSessions(s: Pick<SandboxView, "state" | "connected" | "can">): boolean {
  return allows(s, "sandbox:open") && s.state === "running" && s.connected
}

/** O título; sem ele, o repositório; sem os dois, o ID. */
export function sandboxLabel(s: Pick<SandboxInfo, "id" | "title" | "repoUrl">): string {
  const repo = s.repoUrl
    ?.replace(/\/+$/, "")
    .split("/")
    .pop()
    ?.replace(/\.git$/, "")
  return s.title || repo || s.id
}

export type SeenMap = Record<string, string>

/** Converte a resposta do Relay no modelo de exibição, ordenando sessões por nome. */
export function toSandboxViews(sandboxes: SandboxInfo[], seen: SeenMap, now: Date): SandboxView[] {
  return [...sandboxes]
    .sort((a, b) => a.id.localeCompare(b.id))
    .map((sbx) => ({
      id: sbx.id,
      title: sbx.title ?? "",
      label: sandboxLabel(sbx),
      version: sbx.version,
      // Sem estado explícito (Relay direto, Fase 0), a sandbox conectada está rodando.
      state: sbx.state ?? "running",
      connected: sbx.connected ?? true,
      blueprint: sbx.blueprint,
      repoUrl: sbx.repoUrl,
      branch: sbx.branch,
      saveWip: sbx.saveWip ?? false,
      connectionId: sbx.connectionId,
      lastError: sbx.lastError,
      loss: sbx.loss,
      ownerId: sbx.ownerId,
      ownerName: sbx.ownerName,
      teamId: sbx.teamId,
      originTeam: sbx.originTeam,
      accountTeam: sbx.accountTeam,
      can: sbx.can,
      ports: sbx.ports ?? [],
      size: sbx.size,
      pinned: sbx.pinned,
      lifecycle: sbx.lifecycle,
      // As de outra pessoa não abrem: ficam fora da visão geral, dos avisos e dos atalhos.
      sessions: (allows(sbx, "sandbox:open") ? (sbx.sessions ?? []) : [])
        .map((s) => {
          const key = sessionKey(sbx.id, s.name)
          const lastActivity = new Date(s.lastActivity)
          const seenAt = seen[key] ? new Date(seen[key]) : undefined
          return {
            key,
            sandboxId: sbx.id,
            sandboxLabel: sandboxLabel(sbx),
            name: s.name,
            label: s.title || s.name,
            background: s.background ?? false,
            lastActivity,
            status: sessionStatus(lastActivity, now),
            preview: s.preview ?? [],
            attached: s.attached,
            mode: s.mode,
            input: s.input,
            suggestions: s.suggestions,
            recording: s.recording ?? false,
            unseen: hasUnseenOutput(lastActivity, seenAt),
            alert: withSuggestions(toAlertView(s.alert, seenAt), s.suggestions),
          }
        })
        .sort((a, b) => a.name.localeCompare(b.name)),
    }))
}

/** Sem o instante, vai para o fim. */
const since = (alert: SessionAlertView) => alert.at?.getTime() ?? Number.MAX_SAFE_INTEGER

/** Sessões com alerta: as que esperam a pessoa primeiro, da espera mais antiga à mais nova. */
export function alertedSessions(sessions: SessionView[]): SessionView[] {
  return sessions
    .flatMap((s) => (s.alert ? [{ s, alert: s.alert }] : []))
    .sort((a, b) => Number(b.alert.waiting) - Number(a.alert.waiting) || since(a.alert) - since(b.alert))
    .map(({ s }) => s)
}

/** Todas as sessões: primeiro as que esperam a pessoa, depois as mais recentemente ativas. */
export function sessionsByActivity(sandboxes: SandboxView[]): SessionView[] {
  const all = sandboxes.flatMap((s) => s.sessions)
  const waiting = alertedSessions(all).filter((s) => s.alert?.waiting)
  const others = all.filter((s) => !s.alert?.waiting)
  return [...waiting, ...others.sort((a, b) => b.lastActivity.getTime() - a.lastActivity.getTime())]
}

/** Ordem de navegação por teclado: a mesma da barra lateral sem filtros. */
export function navigationOrder(sandboxes: SandboxView[]): SessionView[] {
  return sandboxes.flatMap((s) => s.sessions)
}

/** Devolve a sessão vizinha (delta = +1 próxima, -1 anterior), com volta circular. */
export function neighborSession(order: SessionView[], currentKey: string | null, delta: 1 | -1): SessionView | null {
  if (order.length === 0) {
    return null
  }
  const index = order.findIndex((s) => s.key === currentKey)
  if (index === -1) {
    return delta === 1 ? order[0] : order[order.length - 1]
  }
  return order[(index + delta + order.length) % order.length]
}

/**
 * Marca uma sessão como vista no instante dado. Quando o dev está olhando a
 * sessão, a última atividade dela também conta como vista.
 */
export function markSeen(seen: SeenMap, key: string, at: Date): SeenMap {
  return { ...seen, [key]: at.toISOString() }
}

/**
 * Registra como "vista" a primeira observação de cada sessão desconhecida, para
 * que saídas posteriores apareçam como novas mesmo em sessões nunca abertas.
 * Devolve null quando não há sessão nova (evita gravações desnecessárias).
 */
export function baselineSeen(seen: SeenMap, sandboxes: SandboxInfo[]): SeenMap | null {
  let next: SeenMap | null = null
  for (const sbx of sandboxes) {
    for (const s of sbx.sessions ?? []) {
      const key = sessionKey(sbx.id, s.name)
      if (!(key in seen)) {
        next ??= { ...seen }
        next[key] = s.lastActivity
      }
    }
  }
  return next
}

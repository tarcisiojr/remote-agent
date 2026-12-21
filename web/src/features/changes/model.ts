import type { AgentActivity, AuditEntry, ChangedFile, WorkspaceChanges } from "@/lib/api"
import { activityLabel } from "@/lib/work"

/** Pasta do repositório na sandbox: some dos caminhos para eles caberem na tela. */
const WORKSPACE = "/home/dev/workspace/"

/** Tipos de passo da linha do tempo: os do agente, os commits e os da plataforma. */
export type TimelineKind = AgentActivity["kind"] | "commit" | "platform-event"

export interface TimelineItem {
  key: string
  at: string
  kind: TimelineKind
  title: string
  /** Texto do passo; em código (mono) quando é caminho ou comando. */
  detail?: string
  code?: boolean
  session?: string
  subagent?: boolean
}

const AGENT_TITLE: Record<AgentActivity["kind"], string> = {
  prompt: "Recebeu uma instrução",
  edit: "Editou",
  command: "Rodou",
  web: "Consultou a internet",
  subagent: "Pôs um subagente para trabalhar",
  platform: "Usou a plataforma",
  failure: "Uma ferramenta falhou",
  done: "Terminou o turno",
  error: "Parou com um erro",
}

const CODE_KINDS = new Set<TimelineKind>(["edit", "command", "failure"])

/** Caminho relativo ao repositório, quando está dentro dele. */
export function relativePath(path: string): string {
  return path.startsWith(WORKSPACE) ? path.slice(WORKSPACE.length) : path
}

function agentItem(a: AgentActivity, i: number): TimelineItem {
  const detail = a.kind === "platform" ? a.tool : a.detail && relativePath(a.detail)
  return {
    key: `agent-${i}-${a.at}`,
    at: a.at,
    kind: a.kind,
    title: a.kind === "failure" && a.tool ? `${AGENT_TITLE.failure}: ${a.tool}` : AGENT_TITLE[a.kind],
    detail: detail || undefined,
    code: CODE_KINDS.has(a.kind),
    session: a.session,
    subagent: a.subagent,
  }
}

/**
 * Junta, do mais novo ao mais antigo, o que o agente fez, os commits e o que
 * a plataforma registrou (MR aberto, tarefa, troca de sandbox).
 */
export function timeline(changes: WorkspaceChanges | undefined, audit: AuditEntry[] = []): TimelineItem[] {
  const items: TimelineItem[] = [
    ...(changes?.activity ?? []).map(agentItem),
    ...(changes?.commits ?? []).map((c) => ({
      key: `commit-${c.hash}`,
      at: c.at,
      kind: "commit" as const,
      title: "Commit",
      detail: `${c.subject} · ${c.hash.slice(0, 7)}`,
    })),
    ...audit.map((e) => ({
      key: `audit-${e.id}`,
      at: e.at,
      kind: "platform-event" as const,
      title: activityLabel(e.action),
      detail: e.detail || undefined,
    })),
  ]
  return items.sort((a, b) => Date.parse(b.at) - Date.parse(a.at))
}

export const FILE_STATUS: Record<ChangedFile["status"], { letter: string; label: string }> = {
  added: { letter: "A", label: "Novo, commitado" },
  modified: { letter: "M", label: "Alterado" },
  deleted: { letter: "D", label: "Apagado" },
  renamed: { letter: "R", label: "Renomeado" },
  untracked: { letter: "N", label: "Novo, fora do git" },
}

export type DiffLineKind = "add" | "remove" | "hunk" | "context" | "meta"

export interface DiffLine {
  kind: DiffLineKind
  text: string
  /** Número da linha no arquivo novo (ou no antigo, na removida). */
  number?: number
}

const GIT_HEADER = /^(diff --git |index |--- |\+\+\+ )/

/** Lê o diff unificado do git em linhas, com o número de cada uma. */
export function parseDiff(patch: string): DiffLine[] {
  const lines: DiffLine[] = []
  let oldLine = 0
  let newLine = 0
  let inHunk = false
  for (const text of patch.replace(/\n$/, "").split("\n")) {
    const hunk = /^@@ -(\d+)(?:,\d+)? \+(\d+)(?:,\d+)? @@/.exec(text)
    if (hunk) {
      oldLine = Number(hunk[1])
      newLine = Number(hunk[2])
      inHunk = true
      lines.push({ kind: "hunk", text })
    } else if (!inHunk) {
      // O cabeçalho repete o nome do arquivo; ficam só os avisos (renomeado, novo...).
      if (!GIT_HEADER.test(text)) lines.push({ kind: "meta", text })
    } else if (text.startsWith("+")) {
      lines.push({ kind: "add", text, number: newLine++ })
    } else if (text.startsWith("-")) {
      lines.push({ kind: "remove", text, number: oldLine++ })
    } else if (text.startsWith("\\")) {
      lines.push({ kind: "meta", text })
    } else {
      lines.push({ kind: "context", text, number: newLine++ })
      oldLine++
    }
  }
  return lines
}

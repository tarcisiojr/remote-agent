import type { PartState, Split, SplitPart, SplitRequest, SplitRoom, SplitState, VariableChoice } from "@/lib/api/types"
import { NO_VARIABLES } from "@/lib/own-variables"
import { ALERT_LABEL, toAlertView } from "@/lib/session-alert"

export const JOIN_KEY = "join"

/** O mínimo para dividir; o máximo é a regra do time ou da organização. */
export const MIN_PARTS = 2

/** Tamanhos que a API aceita. */
export const MAX_GOAL = 1500
export const MAX_PART_TEXT = 4000

/** O que a pessoa lê e o ícone que acompanha: `ask` espera por ela. */
export type Look = "ask" | "wait" | "work" | "done" | "failed" | "off"

const PART: Record<PartState, { label: string; look: Look }> = {
  waiting: { label: "Esperando a vez", look: "wait" },
  starting: { label: "Abrindo a sandbox", look: "work" },
  running: { label: "Trabalhando", look: "work" },
  done: { label: "Pronta", look: "done" },
  failed: { label: "Falhou", look: "failed" },
  skipped: { label: "Dispensada", look: "off" },
  canceled: { label: "Cancelada", look: "off" },
}

const SPLIT: Record<SplitState, { label: string; look: Look }> = {
  proposed: { label: "Espera a sua confirmação", look: "ask" },
  running: { label: "Em andamento", look: "work" },
  joining: { label: "Juntando as partes", look: "work" },
  done: { label: "Terminou", look: "done" },
  canceled: { label: "Cancelada", look: "off" },
}

export const isActive = (s: Split) => s.state === "running" || s.state === "joining"

/** Todas as partes, com a etapa final quando ela já existe. */
export const allParts = (s: Split): SplitPart[] => (s.join ? [...s.parts, s.join] : s.parts)

/** O que o agente da parte espera da pessoa, se espera. */
export function partAlert(p: SplitPart) {
  const alert = toAlertView(p.alert, undefined)
  return alert?.waiting ? alert : undefined
}

/** Se só a pessoa faz a parte andar: responder ao agente, refazer, dispensar ou religar. */
export function partAsks(s: Split, p: SplitPart): boolean {
  if (!isActive(s) || s.held) return false
  return p.state === "failed" || (p.state === "running" && (!!partAlert(p) || p.sandboxState === "suspended"))
}

export function partStatus(s: Split, p: SplitPart): { label: string; look: Look } {
  if (isActive(s) && !s.held && p.state === "running") {
    const alert = partAlert(p)
    if (alert) return { label: `O agente ${ALERT_LABEL[alert.kind]}`, look: "ask" }
    if (p.sandboxState === "suspended") return { label: "Sandbox suspensa", look: "ask" }
  }
  if (p.state === "done" && !p.commit) return { label: "Pronta, sem mudanças", look: "done" }
  return PART[p.state]
}

/** Se a tarefa espera algo da pessoa. */
export const splitAsks = (s: Split) => s.state === "proposed" || !!s.held || allParts(s).some((p) => partAsks(s, p))

export function splitStatus(s: Split): { label: string; look: Look } {
  if (s.held) return { label: "Parada desde o backup", look: "ask" }
  const asking = allParts(s).filter((p) => partAsks(s, p)).length
  if (asking > 0)
    return { label: asking === 1 ? "Uma parte espera você" : `${asking} partes esperam você`, look: "ask" }
  if (s.stopping) return { label: `${SPLIT[s.state].label}, desligando as sandboxes`, look: "work" }
  return SPLIT[s.state]
}

/** Quantas partes já terminaram bem. A dispensada não conta. */
export function progress(s: Split): string {
  const kept = s.parts.filter((p) => p.state !== "skipped")
  if (s.state === "proposed") return kept.length === 1 ? "1 parte" : `${kept.length} partes`
  return `${kept.filter((p) => p.state === "done").length} de ${kept.length} prontas`
}

/** Os MRs ou PRs que a pessoa revisa: o que junta tudo ou, sem ele, os das partes. */
export function changesOf(s: Split): { title: string; url: string }[] {
  if (s.join?.changeUrl) return [{ title: "Com tudo", url: s.join.changeUrl }]
  return s.parts.flatMap((p) => (p.changeUrl ? [{ title: p.title, url: p.changeUrl }] : []))
}

/** O que a pessoa pode fazer com uma parte agora, como a API decide. */
export function partMoves(s: Split, p: SplitPart): { retry: boolean; skip: boolean; finish: boolean } {
  if (!isActive(s) || s.held) return { retry: false, skip: false, finish: false }
  const join = p.key === JOIN_KEY
  const late = s.state === "joining" && !join
  return {
    retry: p.state !== "waiting" && !late,
    skip: !join && !late && p.state !== "skipped",
    // A que falhou também: a pessoa pode ter terminado o trabalho na sandbox, que precisa estar ligada.
    finish: p.state === "running" || (p.state === "failed" && !late && p.sandboxState === "running"),
  }
}

/** Se dá para trocar o MR único por um de cada parte, ou para abrir os que faltaram. */
export function maySeparate(s: Split): "switch" | "missing" | undefined {
  if (s.held || s.state === "proposed" || s.state === "canceled") return undefined
  if (!s.separate) return isActive(s) && !s.join?.changeUrl ? "switch" : undefined
  const opens = (p: SplitPart) => p.state === "done" && p.commit && !p.changeUrl && !s.leftOut?.includes(p.branch ?? "")
  return s.parts.some(opens) ? "missing" : undefined
}

/** O que dizer antes de confirmar uma divisão que não cabe nas sandboxes da pessoa. */
export function roomWarning(r: SplitRoom | undefined): string | undefined {
  if (!r || r.missing === 0) return undefined
  const lacks = r.missing === 1 ? "Falta lugar para 1 sandbox" : `Falta lugar para ${r.missing} sandboxes`
  const others = r.reserved > 0 ? `, e as outras tarefas divididas ainda vão criar ${r.reserved}` : ""
  return `${lacks}: esta tarefa precisa de ${r.need}, e você tem ${r.have} de ${r.limit}${others}. Apague as que não usa ou divida em menos partes.`
}

export interface Draft {
  title: string
  goal: string
  parts: { id: number; title: string; text: string }[]
  separate: boolean
  base: string
  agent: string
  permissionMode: string
  variables: VariableChoice
}

let nextId = 0
export const emptyPart = (title = "", text = "") => ({ id: ++nextId, title, text })

/** O rascunho em branco ou o da proposta de um agente, que não escolhe variáveis nem modo. */
export function draftOf(proposal?: Split): Draft {
  return {
    title: proposal?.title ?? "",
    goal: proposal?.goal ?? "",
    parts: proposal
      ? proposal.parts.map((p) => emptyPart(p.title, p.text ?? ""))
      : Array.from({ length: MIN_PARTS }, () => emptyPart()),
    separate: proposal?.separate ?? false,
    base: proposal?.base ?? "",
    agent: proposal?.agent ?? "",
    permissionMode: proposal?.permissionMode || "bypassPermissions",
    variables: NO_VARIABLES,
  }
}

export function requestOf(d: Draft, permissionMode: boolean): SplitRequest {
  return {
    title: d.title.trim(),
    goal: d.goal.trim() || undefined,
    parts: d.parts.map((p) => ({ title: p.title.trim(), text: p.text.trim() })),
    separate: d.separate || undefined,
    base: d.base.trim() || undefined,
    agent: d.agent || undefined,
    permissionMode: permissionMode ? d.permissionMode : undefined,
    variables: d.variables,
  }
}

export const draftReady = (d: Draft, maxParts: number) =>
  d.title.trim() !== "" &&
  d.parts.length >= MIN_PARTS &&
  d.parts.length <= maxParts &&
  d.parts.every((p) => p.title.trim() !== "" && p.text.trim() !== "")

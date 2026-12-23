import type {
  PolicyOrigin,
  SessionShare,
  Setting,
  ShareAccess,
  SharePart,
  ShareRequest,
  Sharing,
  SharingPolicy,
  Suggestion,
} from "./api/types"
import { DAY, formatDuration, HOUR, MINUTE } from "./duration"

/** Prazos oferecidos; o maior de todos é o limite da API. */
export const SHARE_TIMES = [30 * MINUTE, HOUR, 2 * HOUR, 4 * HOUR, 8 * HOUR, DAY, 3 * DAY, 7 * DAY]
/** O prazo proposto: dá para uma conversa, e ninguém fica com acesso esquecido. */
const PROPOSED = 2 * HOUR
/** Os prazos do controle; o mais longo é o limite da API. */
export const DRIVE_TIMES = [5 * MINUTE, 15 * MINUTE, 30 * MINUTE, HOUR]
/** O que se propõe para o controle, e quanto "Mais tempo" dá. */
export const DRIVE_PROPOSED = 15 * MINUTE

const setting = <T>(value: T, organization?: T): Setting<T> =>
  organization === undefined ? { value, origin: "installation" } : { value: organization, origin: "organization" }

/** Junta a organização e o time como o control plane: o time desliga e encurta, e o que ampliaria não conta. */
export function effectiveSharing(organization: Sharing = {}, team: Sharing = {}): SharingPolicy {
  const byTeam = <T>(value: T) => ({ value, origin: "team" as PolicyOrigin })
  const watch = setting(true, organization.watch)
  const suggest = setting(true, organization.suggest)
  const changes = setting(true, organization.changes)
  const attachments = setting(false, organization.attachments)
  const handoff = setting(true, organization.handoff)
  const outsideTeam = setting(false, organization.outsideTeam)
  const drive = setting(false, organization.drive)
  const driveSeconds = setting(30 * MINUTE, organization.driveSeconds)
  const maxSeconds = setting(DAY, organization.maxSeconds)
  return {
    watch: watch.value && team.watch === false ? byTeam(false) : watch,
    suggest: suggest.value && team.suggest === false ? byTeam(false) : suggest,
    changes: changes.value && team.changes === false ? byTeam(false) : changes,
    attachments: attachments.value && team.attachments === false ? byTeam(false) : attachments,
    handoff: handoff.value && team.handoff === false ? byTeam(false) : handoff,
    outsideTeam: outsideTeam.value && team.outsideTeam === false ? byTeam(false) : outsideTeam,
    drive: drive.value && team.drive === false ? byTeam(false) : drive,
    driveSeconds:
      team.driveSeconds !== undefined && team.driveSeconds < driveSeconds.value
        ? byTeam(team.driveSeconds)
        : driveSeconds,
    maxSeconds:
      team.maxSeconds !== undefined && team.maxSeconds < maxSeconds.value ? byTeam(team.maxSeconds) : maxSeconds,
  }
}

/** Os prazos que cabem na política, com o máximo dela entre eles, e o que se propõe. */
export const shareTimes = (max: number) => timesUpTo(max, SHARE_TIMES, PROPOSED)

/** O mesmo, para o controle. */
export const driveTimes = (max: number) => timesUpTo(max, DRIVE_TIMES, DRIVE_PROPOSED)

function timesUpTo(max: number, offered: number[], proposed: number) {
  const times = [...new Set([...offered.filter((s) => s < max), max])]
  return {
    options: times.map((s) => ({ value: String(s), label: formatDuration(s) })),
    proposed: Math.min(proposed, max),
  }
}

/** O pedido que troca o que a pessoa pode fazer. Sem prazo, a API mantém o do convite. */
export function changeLevel(share: SessionShare): ShareRequest {
  return { email: share.email, level: share.level === "suggest" ? "watch" : "suggest" }
}

/**
 * Os pedidos que ligam ou desligam uma parte para estes convites. O pedido leva o conjunto
 * inteiro: o do time todo só serve se a outra parte está igual para todos.
 */
export function accessRequests(shares: SessionShare[], teamId: string | undefined, part: SharePart, on: boolean) {
  const access = (s: SessionShare) => ({ changes: s.changes, attachments: s.attachments, [part]: on })
  const other: SharePart = part === "changes" ? "attachments" : "changes"
  if (teamId && shares.every((s) => s[other] === shares[0][other])) {
    return [{ teamId, ...access(shares[0]) }] satisfies ShareAccess[]
  }
  return shares.map((s) => ({ shareId: s.id, ...access(s) })) satisfies ShareAccess[]
}

/** O que houve com uma sugestão, para quem a escreveu. */
export function answerText({ state, delivery }: Suggestion, owner: string): string {
  switch (state) {
    case "pending":
      return `Esperando ${owner}`
    case "refused":
      return `${owner} recusou`
    case "expired":
      return "Venceu sem resposta"
    case "withdrawn":
      return "Retirada"
    case "accepted":
      switch (delivery) {
        case "sending":
          return `${owner} aceitou. Enviando ao agente…`
        case "unsent":
          return `${owner} aceitou. O texto está no terminal, ainda sem enviar`
        case "unknown":
          return `${owner} aceitou, mas não deu para confirmar se chegou ao agente`
        case "copied":
          return `${owner} copiou o texto`
        default:
          return `${owner} aceitou, e o agente recebeu`
      }
  }
}

/** Até quando: só a hora se for hoje, senão também o dia. */
export function untilText(expiresAt: string, now: Date): string {
  const at = new Date(expiresAt)
  const today = at.toDateString() === now.toDateString()
  const time = at.toLocaleTimeString("pt-BR", { hour: "2-digit", minute: "2-digit" })
  return today ? time : `${at.toLocaleDateString("pt-BR", { day: "2-digit", month: "2-digit" })} às ${time}`
}

/** "Duda está acompanhando", "Duda e Bia estão acompanhando", "Duda e mais 2 estão acompanhando". */
export function watchingText(names: string[]): string {
  if (names.length === 0) return ""
  const who = names.length > 2 ? `${names[0]} e mais ${names.length - 1}` : names.join(" e ")
  return `${who} ${names.length === 1 ? "está" : "estão"} acompanhando`
}

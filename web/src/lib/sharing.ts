import type { PolicyOrigin, Setting, Sharing, SharingPolicy } from "./api/types"
import { DAY, formatDuration, HOUR, MINUTE } from "./duration"

/** Prazos oferecidos; o maior de todos é o limite da API. */
export const SHARE_TIMES = [30 * MINUTE, HOUR, 2 * HOUR, 4 * HOUR, 8 * HOUR, DAY, 3 * DAY, 7 * DAY]
/** O prazo proposto: dá para uma conversa, e ninguém fica com acesso esquecido. */
const PROPOSED = 2 * HOUR

const setting = <T>(value: T, organization?: T): Setting<T> =>
  organization === undefined ? { value, origin: "installation" } : { value: organization, origin: "organization" }

/** Junta a organização e o time como o control plane: o time desliga e encurta, e o que ampliaria não conta. */
export function effectiveSharing(organization: Sharing = {}, team: Sharing = {}): SharingPolicy {
  const byTeam = <T>(value: T) => ({ value, origin: "team" as PolicyOrigin })
  const watch = setting(true, organization.watch)
  const outsideTeam = setting(false, organization.outsideTeam)
  const maxSeconds = setting(DAY, organization.maxSeconds)
  return {
    watch: watch.value && team.watch === false ? byTeam(false) : watch,
    outsideTeam: outsideTeam.value && team.outsideTeam === false ? byTeam(false) : outsideTeam,
    maxSeconds:
      team.maxSeconds !== undefined && team.maxSeconds < maxSeconds.value ? byTeam(team.maxSeconds) : maxSeconds,
  }
}

/** Os prazos que cabem na política, com o máximo dela entre eles, e o que se propõe. */
export function shareTimes(max: number): { options: { value: string; label: string }[]; proposed: number } {
  const times = [...new Set([...SHARE_TIMES.filter((s) => s < max), max])]
  return {
    options: times.map((s) => ({ value: String(s), label: formatDuration(s) })),
    proposed: Math.min(PROPOSED, max),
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

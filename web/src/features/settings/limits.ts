import type { Limits, LimitsEffect, LimitsUsage } from "@/lib/api"
import { DAY, formatDuration, HOUR, MINUTE } from "@/lib/duration"

export const IDLE_PRESETS = [30 * MINUTE, HOUR, 2 * HOUR, 4 * HOUR, 8 * HOUR, DAY, 0]
export const DONE_SUSPEND_PRESETS = [MINUTE, 5 * MINUTE, 15 * MINUTE, 30 * MINUTE, HOUR]
export const DONE_KEEP_PRESETS = [DAY, 3 * DAY, 7 * DAY, 14 * DAY, 30 * DAY, 0]
export const KEEP_SUSPENDED_PRESETS = [7 * DAY, 14 * DAY, 30 * DAY, 60 * DAY, 90 * DAY, 180 * DAY, 0]
export const KEEP_ON_PRESETS = [0, HOUR, 2 * HOUR, 4 * HOUR, 8 * HOUR, DAY, 3 * DAY, 7 * DAY]
export const PRINT_PRESETS = [HOUR, DAY, 3 * DAY, 7 * DAY, 14 * DAY, 30 * DAY]
export const ACCESS_PRESETS = [5 * MINUTE, 15 * MINUTE, 30 * MINUTE, HOUR, 4 * HOUR, DAY]

export interface DurationOption {
  value: string
  label: string
}

/** Opções de tempo, com a atual e a padrão entre elas; `never` é o texto do zero. */
export function durationOptions(
  presets: number[],
  current: number,
  standard: number,
  never = "",
  /** O zero é o maior dos tempos ("nunca") ou o menor ("não permitir"). */
  zero: "last" | "first" = "last"
): DurationOption[] {
  const rank = (s: number) => (s === 0 && zero === "last" ? Number.MAX_SAFE_INTEGER : s)
  return [...new Set([...presets, current, standard])]
    .sort((a, b) => rank(a) - rank(b))
    .map((s) => ({
      value: String(s),
      label: (s === 0 ? never : formatDuration(s)) + (s === standard ? " (padrão)" : ""),
    }))
}

const count = (n: number, one: string, many: string) => `${n} ${n === 1 ? one : many}`

/** O que há na instalação agora, em uma frase. */
export function usageText(u: LimitsUsage): string {
  const parts = [
    count(u.running, "ligada", "ligadas"),
    count(u.suspended, "suspensa", "suspensas") +
      (u.scheduled ? `, ${count(u.scheduled, "com data para ser apagada", "com data para serem apagadas")}` : ""),
  ]
  const held = u.held
    ? ` A limpeza não apaga ${count(u.held, "suspensa", "suspensas")} com trabalho não enviado ou não conferido.`
    : ""
  return `Agora: ${parts.join(" e ")}.${held}`
}

/** O que salvar os valores faria, uma frase por consequência. */
export function effectTexts(e: LimitsEffect, next: Pick<Limits, "runningPerUser">): string[] {
  const texts: string[] = []
  if (e.deleted) {
    texts.push(
      `${count(e.deleted, "sandbox seria apagada", "sandboxes seriam apagadas")} em 7 dias, com aviso ao dono.`
    )
  }
  if (e.silent) {
    texts.push(
      `${count(e.silent, "sandbox de tarefa concluída, com tudo enviado, sai", "sandboxes de tarefas concluídas, com tudo enviado, saem")} em até 7 dias, sem aviso, no prazo que já valia.`
    )
  }
  if (e.held) {
    texts.push(
      `${count(e.held, "sandbox passaria", "sandboxes passariam")} do prazo, mas não ${
        e.held === 1 ? "seria apagada" : "seriam apagadas"
      }: há trabalho não enviado ou não conferido.`
    )
  }
  if (e.suspended) {
    texts.push(
      `${count(e.suspended, "sandbox sem uso seria suspensa", "sandboxes sem uso seriam suspensas")} em até um minuto.`
    )
  }
  if (e.overRunning) {
    texts.push(
      `${count(e.overRunning, "pessoa já tem", "pessoas já têm")} mais de ${next.runningPerUser} ${
        next.runningPerUser === 1 ? "ligada" : "ligadas"
      }. Nada é desligado, mas ${e.overRunning === 1 ? "ela não liga" : "elas não ligam"} outra até baixar do limite.`
    )
  }
  if (e.resized) {
    texts.push(
      `${count(e.resized, "sandbox mudaria", "sandboxes mudariam")} de tamanho ao ser${e.resized === 1 ? "" : "em"} retomada${e.resized === 1 ? "" : "s"}.`
    )
  }
  return texts
}

const MINUTE = 60
const HOUR = 60 * MINUTE
const DAY = 24 * HOUR

export const IDLE_PRESETS = [30 * MINUTE, HOUR, 2 * HOUR, 4 * HOUR, 8 * HOUR, DAY, 0]
export const DONE_SUSPEND_PRESETS = [MINUTE, 5 * MINUTE, 15 * MINUTE, 30 * MINUTE, HOUR]
export const DONE_KEEP_PRESETS = [DAY, 3 * DAY, 7 * DAY, 14 * DAY, 30 * DAY, 0]

/** Um tempo na maior unidade exata: 5400 vira "90 minutos". */
export function formatDuration(seconds: number): string {
  const [size, one, many] =
    seconds % DAY === 0
      ? [DAY, "dia", "dias"]
      : seconds % HOUR === 0
        ? [HOUR, "hora", "horas"]
        : seconds % MINUTE === 0
          ? [MINUTE, "minuto", "minutos"]
          : [1, "segundo", "segundos"]
  const n = seconds / (size as number)
  return `${n} ${n === 1 ? one : many}`
}

/** Opções de tempo, com a atual e a padrão entre elas; `never` é o texto do zero. */
export function durationOptions(
  presets: number[],
  current: number,
  standard: number,
  never = ""
): { value: string; label: string }[] {
  const rank = (s: number) => (s === 0 ? Number.POSITIVE_INFINITY : s) // "nunca" fica no fim
  return [...new Set([...presets, current, standard])]
    .sort((a, b) => (rank(a) === rank(b) ? 0 : rank(a) - rank(b)))
    .map((s) => ({
      value: String(s),
      label: (s === 0 ? never : formatDuration(s)) + (s === standard ? " (padrão)" : ""),
    }))
}

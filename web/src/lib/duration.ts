export const MINUTE = 60
export const HOUR = 60 * MINUTE
export const DAY = 24 * HOUR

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

/** Quanto falta para um instante: "em 3 dias", "em 2 horas", "em instantes". */
export function formatUntil(date: Date, now: Date): string {
  const seconds = Math.round((date.getTime() - now.getTime()) / 1000)
  if (seconds < MINUTE) {
    return "em instantes"
  }
  const unit = seconds >= 2 * DAY ? DAY : seconds >= HOUR ? HOUR : MINUTE
  return `em ${formatDuration(Math.floor(seconds / unit) * unit)}`
}

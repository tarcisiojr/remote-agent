/** Periodicidades que a tela oferece; "custom" mostra a expressão cron. */
export type Frequency = "hourly" | "daily" | "weekdays" | "weekly" | "custom"

export interface Recurrence {
  frequency: Frequency
  /** HH:MM, para as que têm horário. */
  time: string
  /** 0 é domingo, só em "weekly". */
  day: string
  cron: string
}

export const FREQUENCIES: { value: Frequency; label: string }[] = [
  { value: "hourly", label: "A cada hora" },
  { value: "daily", label: "Todo dia" },
  { value: "weekdays", label: "De segunda a sexta" },
  { value: "weekly", label: "Toda semana" },
  { value: "custom", label: "Personalizada (cron)" },
]

export const WEEK_DAYS = [
  { value: "1", label: "Segunda-feira" },
  { value: "2", label: "Terça-feira" },
  { value: "3", label: "Quarta-feira" },
  { value: "4", label: "Quinta-feira" },
  { value: "5", label: "Sexta-feira" },
  { value: "6", label: "Sábado" },
  { value: "0", label: "Domingo" },
]

export function toCron({ frequency, time, day, cron }: Recurrence): string {
  const [hour, minute] = time.split(":").map(Number)
  switch (frequency) {
    case "hourly":
      return "0 * * * *"
    case "daily":
      return `${minute} ${hour} * * *`
    case "weekdays":
      return `${minute} ${hour} * * 1-5`
    case "weekly":
      return `${minute} ${hour} * * ${day}`
    case "custom":
      return cron.trim()
  }
}

/** Reconhece as periodicidades da tela; qualquer outra expressão é "custom". */
export function fromCron(cron: string): Recurrence {
  const base: Recurrence = { frequency: "custom", time: "09:00", day: "1", cron }
  if (cron === "0 * * * *") return { ...base, frequency: "hourly" }
  const match = /^(\d{1,2}) (\d{1,2}) \* \* (\*|1-5|[0-6])$/.exec(cron)
  if (!match) return base
  const [, minute, hour, day] = match
  const time = `${hour.padStart(2, "0")}:${minute.padStart(2, "0")}`
  if (day === "*") return { ...base, frequency: "daily", time }
  if (day === "1-5") return { ...base, frequency: "weekdays", time }
  return { ...base, frequency: "weekly", time, day }
}

/** A periodicidade em palavras: "Toda semana, segunda-feira às 09:00". */
export function describeCron(cron: string): string {
  const r = fromCron(cron)
  if (r.frequency === "custom") return `Cron ${cron}`
  const label = FREQUENCIES.find((f) => f.value === r.frequency)?.label
  if (r.frequency === "hourly") return label ?? ""
  const day = r.frequency === "weekly" ? `${WEEK_DAYS.find((d) => d.value === r.day)?.label.toLowerCase()} ` : ""
  return `${label}, ${day}às ${r.time}`
}

/** Quando será a próxima execução, no fuso de quem está vendo. */
export function formatNextRun(date: Date, now: Date): string {
  const time = date.toLocaleTimeString("pt-BR", { hour: "2-digit", minute: "2-digit" })
  const tomorrow = new Date(now)
  tomorrow.setDate(now.getDate() + 1)
  if (date.toDateString() === now.toDateString()) return `hoje às ${time}`
  if (date.toDateString() === tomorrow.toDateString()) return `amanhã às ${time}`
  return `${date.toLocaleDateString("pt-BR", { weekday: "short", day: "2-digit", month: "2-digit" })} às ${time}`
}

import type { PrintAudience, TriggerPrints } from "@/lib/api"

const CHOICES = ["1", "2", "3", "5", "10"] as const

const upTo = (n: number) => (n === 1 ? "até 1 print" : `até ${n} prints`)

/** "off", ou quantos prints o agente publica em cada MR. */
export const printsChoice = (prints?: TriggerPrints | null) => (prints ? String(prints.max) : "off")

/** Sem saber quem veria as imagens, não há o que ligar. */
export const printsOf = (choice: string, audience?: PrintAudience): TriggerPrints | undefined =>
  choice === "off" || !audience ? undefined : { max: Number(choice), audience }

export const printsSummary = (prints?: TriggerPrints | null) =>
  prints ? `Publica ${upTo(prints.max)} por MR` : "Não publica prints"

/** Pela API, o limite pode ser outro que não os da lista. */
export const printsOptions = (choice: string) => [
  { value: "off", label: "Só a pessoa publica" },
  ...[...new Set([...CHOICES, ...(choice === "off" ? [] : [choice])])]
    .sort((a, b) => Number(a) - Number(b))
    .map((value) => ({ value, label: `O agente publica ${upTo(Number(value))} por MR` })),
]

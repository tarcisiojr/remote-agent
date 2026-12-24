/** O que aparece na tela, ou o tamanho novo dela, com o tempo em segundos desde o começo. */
export type CastEvent = { at: number; output: string } | { at: number; size: { cols: number; rows: number } }

/** Uma gravação em asciicast v2, pronta para tocar. */
export interface Cast {
  cols: number
  rows: number
  events: CastEvent[]
}

/** Os limites do terminal: um arquivo que peça mais travaria o navegador. */
const MAX_SIDE = 1000
const side = (n: unknown) => (Number.isInteger(n) ? Math.min(MAX_SIDE, Math.max(1, Number(n))) : 1)

/** Lê um asciicast v2. Uma linha quebrada é um erro: a gravação não aparece pela metade como se fosse inteira. */
export function parseCast(text: string): Cast {
  const [first, ...lines] = text.split("\n")
  const header = JSON.parse(first) as { version?: unknown; width?: unknown; height?: unknown }
  if (header.version !== 2) {
    throw new Error("O formato da gravação não é conhecido.")
  }
  const events: CastEvent[] = []
  let last = 0
  for (const line of lines) {
    if (!line) continue
    const [at, kind, data] = JSON.parse(line) as [number, string, string]
    last = Math.max(last, at)
    if (kind === "o") {
      events.push({ at: last, output: data })
    } else if (kind === "r") {
      const [cols, rows] = data.split("x").map(Number)
      events.push({ at: last, size: { cols: side(cols), rows: side(rows) } })
    }
  }
  return { cols: side(header.width), rows: side(header.height), events }
}

/** Quanto do tempo parado se mantém ao pulá-lo: dá para ver que houve uma pausa. */
export const IDLE_KEPT = 1

/** Quando cada evento toca, em segundos. Com skipIdle, uma pausa longa vira uma de IDLE_KEPT. */
export function timeline(events: CastEvent[], skipIdle: boolean): number[] {
  let skipped = 0
  return events.map(({ at }, i) => {
    const pause = at - (events[i - 1]?.at ?? 0)
    if (skipIdle && pause > IDLE_KEPT) {
      skipped += pause - IDLE_KEPT
    }
    return at - skipped
  })
}

/** Quantos eventos já aconteceram neste instante. */
export function eventsUntil(times: number[], position: number): number {
  let [low, high] = [0, times.length]
  while (low < high) {
    const middle = (low + high) >> 1
    if (times[middle] <= position) low = middle + 1
    else high = middle
  }
  return low
}

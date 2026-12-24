import type { Lifecycle, SandboxSize } from "./api"
import { DAY, formatUntil } from "./duration"

/** O que vai acontecer com a sandbox sem ninguém mexer, e por quê. */
export interface LifecycleText {
  /** Uma linha curta para a lista; ausente quando não há o que decidir agora. */
  short?: string
  /** A frase inteira. */
  full: string
}

const DATE = new Intl.DateTimeFormat("pt-BR", { day: "numeric", month: "long" })
const TIME = new Intl.DateTimeFormat("pt-BR", { day: "numeric", month: "numeric", hour: "2-digit", minute: "2-digit" })

const HOLD: Record<NonNullable<Lifecycle["hold"]>, LifecycleText> = {
  pinned: { full: "Fixada: a limpeza não a apaga." },
  unsent: {
    short: "tem trabalho não enviado",
    full: "Não será apagada: há trabalho que não foi enviado ao repositório.",
  },
  unknown: {
    short: "trabalho não conferido",
    full: "Não será apagada: não deu para saber se há trabalho sem enviar. Retomar e suspender confere de novo.",
  },
}

const AWAKE: Record<Exclude<NonNullable<Lifecycle["awake"]>, "kept">, string> = {
  terminal: "Continua ligada enquanto houver um terminal aberto.",
  editor: "Continua ligada enquanto houver um editor conectado.",
  busy: "Continua ligada enquanto o agente roda um comando.",
  unseen: "Sem contato com a sandbox agora, então ela não será suspensa.",
}

/** De quem é o prazo, quando não é o da instalação. */
const RULE = { installation: "", organization: " Prazo da organização.", team: " Prazo do time." }

/** Data de exclusão perto o bastante para aparecer na lista. */
const SOON = 7 * DAY * 1000

/** Explica o próximo passo automático; null quando não há nenhum. */
export function lifecycleText(lifecycle: Lifecycle | undefined, now: Date): LifecycleText | null {
  if (!lifecycle) {
    return null
  }
  const { hold, awake, deleteAt, suspendAt, deleteNoticed, done, origin = "installation" } = lifecycle
  if (hold) {
    return HOLD[hold]
  }
  if (deleteAt) {
    const at = new Date(deleteAt)
    const until = formatUntil(at, now)
    return {
      short: deleteNoticed || at.getTime() - now.getTime() <= SOON ? `será apagada ${until}` : undefined,
      full: `Será apagada em ${DATE.format(at)} (${until}), se ninguém a retomar${done ? ": a tarefa foi concluída" : ""}.${RULE[origin]}`,
    }
  }
  if (awake && awake !== "kept") {
    return { full: AWAKE[awake] }
  }
  if (!suspendAt) {
    return null
  }
  const at = new Date(suspendAt)
  if (awake) {
    return { full: `Mantida ligada até ${TIME.format(at)}, mesmo sem uso.` }
  }
  return {
    full: `Será suspensa ${formatUntil(at, now)} se continuar sem uso${done ? ": a tarefa foi concluída" : ""}.${RULE[origin]}`,
  }
}

/** Memória em GB, ou em MB quando não é inteira. */
export function formatMemory(mb: number): string {
  return mb % 1024 === 0 ? `${mb / 1024} GB` : `${mb} MB`
}

/** "Médio · 2 CPUs · 4 GB". */
export function sizeLabel(size: SandboxSize): string {
  return `${size.name} · ${size.cpus} ${size.cpus === 1 ? "CPU" : "CPUs"} · ${formatMemory(size.memoryMb)}`
}

/** No Select, o tamanho vazio vira um valor próprio. */
export const BLUEPRINT_SIZE = " blueprint" // nenhum tamanho começa com espaço

/** Escolha do tamanho: o do blueprint ou um dos permitidos. */
export function sizeOptions(sizes: SandboxSize[]): { value: string; label: string }[] {
  return [
    { value: BLUEPRINT_SIZE, label: "O do blueprint" },
    ...sizes.map((s) => ({ value: s.name, label: sizeLabel(s) })),
  ]
}

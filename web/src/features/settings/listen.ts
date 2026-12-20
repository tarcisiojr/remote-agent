import type { Trigger, TriggerListen } from "@/lib/api"

/** Marca usada quando a pessoa não escolhe outra. */
export const DEFAULT_MENTION = "/agent"

export const LISTEN_OPTIONS: { value: TriggerListen; label: string; help: string }[] = [
  {
    value: "task",
    label: "Todo comentário da tarefa",
    help: "A label inicia a tarefa. Depois, todo comentário na issue ou no MR dela vai ao agente, menos os que começam com @alguém.",
  },
  {
    value: "mention",
    label: "Só comentários com uma marca",
    help: "O agente só recebe comentários que começam com a marca. Numa issue sem label, a marca também inicia a tarefa.",
  },
  {
    value: "all",
    label: "Tudo, e o agente decide",
    help: "Toda issue nova e todo comentário vão ao agente, sem precisar de label. Ele avalia e só responde quando tem o que dizer. Cada issue abre uma sandbox e gasta o seu plano do agente.",
  },
]

/** O que aciona o gatilho, em poucas palavras. */
export function listenSummary({ listen, mention }: Pick<Trigger, "listen" | "mention">): string {
  if (listen === "mention") {
    return `Comentários com ${mention}`
  }
  return listen === "all" ? "Recebe tudo e decide se age" : "Todo comentário da tarefa"
}

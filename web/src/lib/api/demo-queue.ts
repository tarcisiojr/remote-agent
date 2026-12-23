import { ApiError, type QueueItem } from "./types"

const HOUR = 3_600_000
const DAY = 24 * HOUR

/** A fila da demonstração: um gatilho sem vaga, outro sem verba e uma tarefa que voltou de um backup. */
export function demoQueue(now: () => number) {
  const t0 = now()
  const at = (ms: number) => new Date(ms).toISOString()
  const api = {
    triggerId: "trg-api",
    triggerName: "https://gitlab.com/empresa/api.git",
    ownerId: "demo",
    ownerName: "Você",
  }
  const shop = {
    triggerId: "trg-loja",
    triggerName: "https://gitlab.com/empresa/loja.git",
    ownerId: "bia",
    ownerName: "Bia",
    teamId: "team-web",
  }
  const task = (from: typeof api, number: number, title: string, hours: number, position: number): QueueItem => ({
    ...from,
    id: `tsk-fila${number}`,
    kind: "task",
    title,
    number,
    url: `${from.triggerName.replace(/\.git$/, "")}/-/issues/${number}`,
    reason: "limit",
    detail: "esperando uma vaga: o limite é de 3 sandboxes ligadas ao mesmo tempo",
    since: at(t0 - hours * HOUR),
    deadline: at(t0 - hours * HOUR + 35 * DAY),
    position,
    can: ["task:cancel"],
  })
  const noBudget = {
    reason: "team_budget" as const,
    detail: "esperando o orçamento do time: volta em 1º de janeiro, ou quando a administração aumentar",
  }
  let items: QueueItem[] = [
    {
      ...task(api, 97, "Trocar a biblioteca de datas", 70, 1),
      reason: "restored",
      detail: "voltou de um backup, e pode já ter sido feita: confira e confirme para ela começar",
      can: ["task:cancel", "trigger:run"],
    },
    {
      ...task(shop, 31, "Calcular o frete por região quando o carrinho tem itens de mais de um depósito", 26, 1),
      ...noBudget,
    },
    { ...task(shop, 34, "Cupom vencido aparece como válido", 20, 2), ...noBudget },
    {
      ...shop,
      ...noBudget,
      id: "rev-fila1",
      kind: "review",
      title: "Aceitar cupons no carrinho",
      number: 48,
      url: "https://gitlab.com/empresa/loja/-/merge_requests/48",
      since: at(t0 - 5 * HOUR),
      can: [],
    },
    task(api, 131, "Paginação da lista de pedidos", 2, 2),
  ]
  const keep = (gone: (item: QueueItem) => boolean) => {
    const count = items.filter(gone).length
    items = items.filter((item) => !gone(item))
    return { count }
  }
  const waiting = (id: string) => {
    const item = items.find((i) => i.id === id && i.kind === "task")
    if (!item) throw new ApiError(409, "conflict", "A tarefa já começou ou já saiu da fila.")
    return item
  }
  return {
    async listQueue() {
      return items.map((item) => ({ ...item }))
    },
    async cancelTask(id: string) {
      waiting(id)
      keep((item) => item.id === id)
    },
    async cancelQueue(triggerId: string) {
      return keep((item) => item.triggerId === triggerId && item.kind === "task")
    },
    // Confirmada, há vaga para ela: começa na hora.
    async confirmTask(id: string) {
      waiting(id)
      keep((item) => item.id === id && item.reason === "restored")
    },
    async confirmQueue(triggerId: string) {
      return keep((item) => item.triggerId === triggerId && item.reason === "restored")
    },
  }
}

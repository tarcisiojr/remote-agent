import { CircleAlertIcon } from "lucide-react"

/** Por que um gatilho ou uma tarefa agendada não trabalha, com quem pode mudar isso. */
export function Stopped({ reason }: { reason: string }) {
  if (!reason) return null
  return (
    <p className="flex items-start gap-1.5 text-xs whitespace-normal">
      <CircleAlertIcon aria-hidden className="mt-px size-3.5 shrink-0 text-warning" />
      <span className="min-w-0 break-words">Parado: {reason}.</span>
    </p>
  )
}

import { Badge } from "@/components/ui/badge"

/** Quantas sessões esperam a pessoa. Fica por cima do ícone: aparecer ou sumir não move os vizinhos. */
export function WaitingBadge({ count }: { count: number }) {
  return (
    count > 0 && (
      <Badge
        aria-hidden
        className="absolute bottom-1/2 left-1/2 mb-0.5 ml-0.5 h-4 min-w-4 px-1 text-[0.6875rem] tabular-nums"
      >
        {count}
      </Badge>
    )
  )
}

export function waitingLabel(count: number): string {
  return `${count} ${count === 1 ? "sessão espera" : "sessões esperam"} você`
}

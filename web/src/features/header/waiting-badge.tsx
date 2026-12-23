import { Badge } from "@/components/ui/badge"

/** Quantas sessões e contas de código esperam a pessoa. Fica por cima do ícone: aparecer ou sumir não move os vizinhos. */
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

/** O que espera a pessoa: sessões e contas de código que pararam. */
export interface Waiting {
  sessions: number
  accounts: number
}

export function waitingLabel({ sessions, accounts }: Waiting): string {
  const what = [
    sessions > 0 && `${sessions} ${sessions === 1 ? "sessão" : "sessões"}`,
    accounts > 0 && `${accounts} ${accounts === 1 ? "conta de código" : "contas de código"}`,
  ].filter(Boolean)
  return `${what.join(" e ")} ${sessions + accounts === 1 ? "espera" : "esperam"} você`
}

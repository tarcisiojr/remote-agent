import { Badge } from "@/components/ui/badge"

/** Quantas sessões, contas de código e conexões esperam a pessoa. Fica por cima do ícone: aparecer ou sumir não move os vizinhos. */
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

/** O que espera a pessoa: sessões, contas de código e conexões a servidores MCP que pararam. */
export interface Waiting {
  sessions: number
  accounts: number
  logins: number
}

export const waitingTotal = ({ sessions, accounts, logins }: Waiting): number => sessions + accounts + logins

export function waitingLabel(waiting: Waiting): string {
  const { sessions, accounts, logins } = waiting
  const what = [
    sessions > 0 && `${sessions} ${sessions === 1 ? "sessão" : "sessões"}`,
    accounts > 0 && `${accounts} ${accounts === 1 ? "conta de código" : "contas de código"}`,
    logins > 0 && `${logins} ${logins === 1 ? "conexão MCP" : "conexões MCP"}`,
  ].filter((w) => w !== false)
  return `${new Intl.ListFormat("pt-BR").format(what)} ${waitingTotal(waiting) === 1 ? "espera" : "esperam"} você`
}

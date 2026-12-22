import { CircleAlertIcon } from "lucide-react"

import { FieldDescription, FieldError } from "@/components/ui/field"
import { connectionsAt, useConnections, useTeamAccounts } from "@/features/connections/use-connections"
import { commandersOf, type Commanders } from "@/lib/commanders"
import { SCM, type ScmProvider } from "@/lib/scm"

const at = (names: string[]) => names.map((n) => `@${n}`).join(", ")

export interface Commanding extends Commanders {
  /** Ninguém comandaria: a plataforma recusaria o gatilho. */
  nobody: boolean
}

/** Quem comandaria o agente com a conta do time; nulo, o gatilho age com a conta de uma pessoa. */
export function useCommanding(
  withTeamAccount: boolean,
  repoUrl: string,
  teamId: string,
  allowed: string[]
): Commanding | null {
  const mine = useConnections().data
  const team = useTeamAccounts(teamId, withTeamAccount).data
  if (!withTeamAccount || !mine || !team) return null
  const names = (list: typeof mine) => connectionsAt(list, repoUrl).map((c) => c.username)
  const who = commandersOf(names(mine), names(team.items), allowed)
  return { ...who, nobody: who.users.length === 0 }
}

/** Diz quem comanda, quem foi liberado à toa e, sem ninguém, o que fazer. */
export function CommandingNote({ who, provider }: { who: Commanding; provider: ScmProvider }) {
  return (
    <>
      {who.nobody ? (
        <FieldError>
          Ninguém comandaria o agente: a conta do time não comanda. Conecte a sua conta pessoal do {SCM[provider].name}{" "}
          em Contas de código ou libere o usuário de alguém.
        </FieldError>
      ) : (
        <FieldDescription>
          Comandam o agente: <span className="font-mono text-xs break-words text-foreground">{at(who.users)}</span>.
        </FieldDescription>
      )}
      <IgnoredUsers users={who.ignored} />
    </>
  )
}

/** Contas do time liberadas por engano: nenhuma comanda o agente. */
export function IgnoredUsers({ users }: { users?: string[] }) {
  if (!users?.length) return null
  return (
    <p className="flex items-start gap-1.5 text-xs whitespace-normal">
      <CircleAlertIcon aria-hidden className="mt-px size-3.5 shrink-0 text-warning" />
      <span className="min-w-0 break-words">
        <span className="font-mono">{at(users)}</span>{" "}
        {users.length === 1 ? "é conta do time e não comanda" : "são contas do time e não comandam"}: tire da lista.
      </span>
    </p>
  )
}

/** Com que nome do servidor o agente age, quando a conta é do time. */
export function ActsAs({ username }: { username?: string }) {
  if (!username) return null
  return (
    <p className="text-xs break-words whitespace-normal text-muted-foreground">
      Age como <span className="font-mono">@{username}</span>, conta do time
    </p>
  )
}

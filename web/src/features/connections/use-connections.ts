import { useState } from "react"
import { useQueries, useQuery } from "@tanstack/react-query"

import { useMe } from "@/features/auth/auth-gate"
import { useDebounced } from "@/hooks/use-debounced"
import { api } from "@/lib/api"
import type { Connection, TeamAccounts } from "@/lib/api/types"
import { allows } from "@/lib/permissions"
import { queryKeys } from "@/lib/query-keys"
import { covers, repoName } from "@/lib/repo-rule"
import { validateRepoUrl } from "@/lib/repo-url"
import { hostOf } from "@/lib/scm"

/** As contas de código da pessoa. */
export function useConnections() {
  return useQuery({ queryKey: queryKeys.connections, queryFn: () => api.listConnections() })
}

const STOPPED_EVERY = 60_000

/** As contas que pararam e esperam a pessoa, dela e dos times de que ela cuida, conferidas de tempos em tempos. */
export function useStoppedAccounts(): Connection[] {
  const teams = useMe().teams.filter((t) => allows(t, "team:accounts_manage"))
  const ofTeams = useQueries({
    queries: teams.map((t) => ({
      queryKey: queryKeys.teamAccounts(t.id),
      queryFn: () => api.listTeamAccounts(t.id),
      refetchInterval: STOPPED_EVERY,
    })),
  })
  const { data } = useQuery({
    queryKey: queryKeys.connections,
    queryFn: () => api.listConnections(),
    refetchInterval: STOPPED_EVERY,
  })
  // Desligadas pela regra, as de um time não esperam ninguém.
  const robots = ofTeams.flatMap((q) => (q.data?.rules.enabled ? q.data.items : []))
  return [...(data ?? []), ...robots].filter((c) => c.reconnect)
}

/** As contas de um time, para quem é dele ou cuida delas. */
export function useTeamAccounts(teamId: string, enabled = true) {
  return useQuery({
    queryKey: queryKeys.teamAccounts(teamId),
    queryFn: () => api.listTeamAccounts(teamId),
    enabled: enabled && teamId !== "",
  })
}

/** As que o time pode usar agora; desligadas, nenhuma. */
const usable = (accounts: TeamAccounts | undefined): Connection[] =>
  accounts?.rules.enabled ? accounts.items.filter((c) => c.repositories.all || c.repositories.only.length > 0) : []

/** Contas em que procurar repositórios para uma sandbox: as da pessoa e as do time dela. */
export function useSandboxAccounts(teamId = "", enabled = true): Connection[] {
  const mine = useConnections().data ?? []
  return [...mine, ...usable(useTeamAccounts(teamId, enabled).data)]
}

/** Se a lista da conta alcança o repositório. */
const reaches = ({ repositories: { all, only } }: Connection, repoUrl: string) =>
  all || only.some((entry) => covers(entry, repoName(repoUrl)))

/** Os nomes dos times da pessoa que têm uma conta para ela usar, neste repositório se ele for dado. */
export function useMyTeamAccounts(enabled: boolean, repoUrl = ""): string[] {
  const { teams } = useMe()
  const found = useQueries({
    queries: teams.map((t) => ({
      queryKey: queryKeys.teamAccounts(t.id),
      queryFn: () => api.listTeamAccounts(t.id),
      enabled,
    })),
  })
  return teams.filter((_, i) => usable(found[i].data).some((c) => !repoUrl || reaches(c, repoUrl))).map((t) => t.name)
}

/** Contas no mesmo servidor de um endereço. */
export function connectionsAt(connections: Connection[], url: string): Connection[] {
  const host = hostOf(url)
  return host ? connections.filter((c) => hostOf(c.baseUrl) === host) : []
}

/**
 * Se há o que escolher para um recurso que já existe: mais de uma conta serve,
 * ou a dele foi apagada. Quem tem uma conta só não vê a escolha; a de um time
 * conta quando está liberada para o repositório, e nunca entra sozinha.
 */
export function canChooseAccount(connections: Connection[] | undefined, repoUrl = "", connectionId = ""): boolean {
  if (!connections || !repoUrl) return false
  const here = connectionsAt(connections, repoUrl).filter((c) => !c.teamId || reaches(c, repoUrl))
  if (!connectionId && here.some((c) => c.teamId)) return true
  return here.length > 1 || (connectionId !== "" && !here.some((c) => c.id === connectionId))
}

export interface AccountChoice {
  candidates: Connection[]
  /** A conta que vale: a escolhida pela pessoa, a atual ou a do repositório. */
  selected: string
  /** A escolhida pela pessoa, para enviar; sem ela, quem decide é a plataforma. */
  picked: string | undefined
  pick: (id: string) => void
  /** Nenhuma conta é do servidor do repositório. */
  missing: boolean
  /** A conta atual foi apagada ou deixou de servir. */
  gone: boolean
  /** Falta escolher: a plataforma recusaria o pedido. */
  undecided: boolean
  /** Quem não deixa trabalhar no repositório e quem pode mudar isso; vazio, pode. */
  blocked: string
  /** A conta que vale, quando é do time. */
  robot: Connection | undefined
}

/**
 * A conta que um repositório usa, decidida pela plataforma enquanto se digita a
 * URL. `current` é a do recurso que já existe, e `teamId`, o time dele: a lista
 * de repositórios do time também decide. `unattended` é um gatilho ou
 * agendamento: num novo, a conta do time vem antes da pessoal; com `existing`, ela
 * não entra sozinha. `prefer` é o usuário da conta do time de quem foi copiado.
 */
export function useAccountChoice(
  repoUrl: string,
  current = "",
  teamId = "",
  { unattended = false, existing = false, prefer = "" } = {}
): AccountChoice {
  const [choice, setChoice] = useState({ id: "", host: "" })
  const url = useDebounced(repoUrl)
  const valid = url !== "" && validateRepoUrl(url) === null
  // A conta escolhida só vale no servidor em que foi escolhida.
  const chosen = choice.host === hostOf(url) ? choice.id : ""
  const connectionId = chosen || current
  const match = useQuery({
    queryKey: queryKeys.connectionMatch(url, teamId, connectionId, unattended, existing),
    queryFn: () =>
      api.matchConnection(url, {
        teamId,
        connectionId,
        ...(unattended && { unattended }),
        ...(existing && { existing }),
      }),
    enabled: valid,
    // Trocar a conta ou o time não muda as opções: elas ficam até a resposta nova.
    placeholderData: (previous, query) => (query?.queryKey[2] === url ? previous : undefined),
  })
  // Enquanto a URL muda, a resposta é da anterior: uma escolha antiga não vale.
  const data = valid && url === repoUrl ? match.data : undefined
  const candidates = data?.candidates ?? []
  const has = (id: string) => candidates.some((c) => c.id === id)
  const picked = has(chosen) ? chosen : undefined
  const gone = !!data && current !== "" && !has(current)
  const preferred = prefer && !current ? candidates.find((c) => c.teamId && c.username === prefer)?.id : undefined
  const selected = picked ?? (gone ? "" : current || preferred || (data?.connectionId ?? ""))
  return {
    candidates,
    // A identidade não muda sozinha: sem a conta atual, a pessoa escolhe outra.
    selected,
    picked,
    pick: (id) => setChoice({ id, host: hostOf(url) ?? "" }),
    missing: !!data && candidates.length === 0,
    gone,
    undecided: !picked && !current && !preferred && data?.reason === "connection_ambiguous",
    blocked: match.isPlaceholderData ? "" : (data?.blocked ?? ""),
    robot: candidates.find((c) => c.id === selected && c.teamId),
  }
}

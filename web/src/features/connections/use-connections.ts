import { useState } from "react"
import { useQuery } from "@tanstack/react-query"

import { useDebounced } from "@/hooks/use-debounced"
import { api } from "@/lib/api"
import type { Connection } from "@/lib/api/types"
import { queryKeys } from "@/lib/query-keys"
import { validateRepoUrl } from "@/lib/repo-url"
import { hostOf } from "@/lib/scm"

/** As contas de código da pessoa. */
export function useConnections() {
  return useQuery({ queryKey: queryKeys.connections, queryFn: () => api.listConnections() })
}

/** Contas no mesmo servidor de um endereço. */
export function connectionsAt(connections: Connection[], url: string): Connection[] {
  const host = hostOf(url)
  return host ? connections.filter((c) => hostOf(c.baseUrl) === host) : []
}

/**
 * Se há o que escolher para um recurso que já existe: mais de uma conta serve,
 * ou a dele foi apagada. Quem tem uma conta só não vê a escolha.
 */
export function canChooseAccount(connections: Connection[] | undefined, repoUrl = "", connectionId = ""): boolean {
  if (!connections || !repoUrl) return false
  const here = connectionsAt(connections, repoUrl)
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
  /** A conta atual foi apagada. */
  gone: boolean
  /** Falta escolher: a plataforma recusaria o pedido. */
  undecided: boolean
}

/**
 * A conta que um repositório usa, decidida pela plataforma enquanto se digita a
 * URL. `current` é a do recurso que já existe.
 */
export function useAccountChoice(repoUrl: string, current = ""): AccountChoice {
  const [choice, setChoice] = useState("")
  const url = useDebounced(repoUrl)
  const valid = url !== "" && validateRepoUrl(url) === null
  const match = useQuery({
    queryKey: queryKeys.connectionMatch(url),
    queryFn: () => api.matchConnection(url),
    enabled: valid,
  })
  // Enquanto a URL muda, a resposta é da anterior: uma escolha antiga não vale.
  const data = valid && url === repoUrl ? match.data : undefined
  const candidates = data?.candidates ?? []
  const has = (id: string) => candidates.some((c) => c.id === id)
  const picked = has(choice) ? choice : undefined
  const gone = !!data && current !== "" && !has(current)
  return {
    candidates,
    // A identidade não muda sozinha: sem a conta atual, a pessoa escolhe outra.
    selected: picked ?? (gone ? "" : current || (data?.connectionId ?? "")),
    picked,
    pick: setChoice,
    missing: !!data && candidates.length === 0,
    gone,
    undecided: !picked && !current && data?.reason === "connection_ambiguous",
  }
}

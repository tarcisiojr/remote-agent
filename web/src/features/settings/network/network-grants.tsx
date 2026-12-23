import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"

import { api, type NetworkGrant } from "@/lib/api"
import { day } from "@/lib/image-check"
import { queryKeys } from "@/lib/query-keys"
import { toastError } from "@/lib/toast-error"
import { ConfirmDeleteButton } from "../confirm-delete-button"
import { LoadError } from "../load-error"
import { SettingsGroupBlock } from "../settings-section"

/** Destinos de fora da organização, liberados só a um blueprint ou a um time; sem nenhum, não aparece. */
export function NetworkGrants() {
  const list = useQuery({ queryKey: queryKeys.networkGrants, queryFn: () => api.listNetworkGrants() })
  if (!list.isError && !list.data?.length) return null
  return (
    <SettingsGroupBlock title="Liberados por blueprint e por time">
      {list.isError && !list.data && (
        <LoadError
          what="os destinos liberados por blueprint e por time"
          error={list.error}
          onRetry={() => void list.refetch()}
        />
      )}
      {!!list.data?.length && (
        <ul
          aria-label="Liberados por blueprint e por time"
          className="flex max-w-xl flex-col divide-y divide-border border-y border-border"
        >
          {list.data.map((g) => (
            <GrantRow key={`${g.teamId ?? g.blueprintId} ${g.host}`} grant={g} />
          ))}
        </ul>
      )}
    </SettingsGroupBlock>
  )
}

function GrantRow({ grant: g }: { grant: NetworkGrant }) {
  const queryClient = useQueryClient()
  const name = g.teamId ? `time ${g.team}` : `blueprint ${g.blueprint}`
  const revoke = useMutation({
    mutationFn: () => (g.teamId ? api.revokeTeamHost(g.teamId, g.host) : api.revokeNetworkGrant(g.blueprintId, g.host)),
    onSettled: () => queryClient.invalidateQueries({ queryKey: queryKeys.network }),
    onError: toastError("Não foi possível encerrar a liberação"),
  })
  return (
    <li className="flex items-center gap-3 py-2">
      <div className="flex min-w-0 flex-col gap-0.5">
        <span className="font-mono text-sm break-all">{g.host}</span>
        <span className="text-xs text-muted-foreground">
          {g.teamId ? `Time ${g.team}` : `Blueprint ${g.blueprint}`},{" "}
          {g.expiresAt ? `até ${day(g.expiresAt)}` : "sem prazo"}, por {g.createdBy}
        </span>
        <span className="text-xs break-words text-muted-foreground">{g.reason}</span>
        {g.outsideList && <span className="text-xs">Fora da lista deste blueprint: ainda não vale.</span>}
      </div>
      <ConfirmDeleteButton
        label={`Encerrar ${g.host} no ${name}`}
        title={`Encerrar o acesso a ${g.host}?`}
        description={`As sandboxes do ${name} deixam de alcançar este destino em até 20 segundos, inclusive nas conexões abertas.`}
        confirmLabel="Encerrar"
        className="ml-auto shrink-0"
        disabled={revoke.isPending}
        onConfirm={() => revoke.mutate()}
      />
    </li>
  )
}

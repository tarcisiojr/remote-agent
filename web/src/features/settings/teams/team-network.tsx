import { useRef, useState } from "react"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { CircleCheckIcon, ClockIcon, PlusIcon } from "lucide-react"

import { Button } from "@/components/ui/button"
import { Skeleton } from "@/components/ui/skeleton"
import { useMe } from "@/features/auth/auth-gate"
import { MyRequests, useMyRequests } from "@/features/network/my-requests"
import { RequestHost } from "@/features/network/request-host"
import { api, type Team } from "@/lib/api"
import { day } from "@/lib/image-check"
import { allows } from "@/lib/permissions"
import { queryKeys } from "@/lib/query-keys"
import { toastError } from "@/lib/toast-error"
import { ConfirmDeleteButton } from "../confirm-delete-button"
import { LoadError } from "../load-error"

/** Destinos da internet que só as sandboxes do time alcançam: os membros veem e pedem. */
export function TeamNetwork({ team }: { team: Team }) {
  const manages = allows(useMe(), "network:manage")
  const network = useQuery({ queryKey: queryKeys.teamNetwork(team.id), queryFn: () => api.getTeamNetwork(team.id) })
  const [asking, setAsking] = useState(false)
  const title = useRef<HTMLHeadingElement>(null)
  const focusTitle = () => title.current?.focus() // o botão que tinha o foco some
  const mine = useMyRequests({ teamId: team.id }) // aparecem embaixo, com a opção de retirar
  const waiting =
    network.data?.waiting.filter((host) => !mine.some((r) => r.status === "pending" && r.host === host)) ?? []
  const empty = network.data?.hosts.length === 0 && waiting.length === 0
  return (
    <section aria-labelledby={`${team.id}-network`} className="flex flex-col gap-3 border-t border-border pt-4">
      <div className="flex flex-col gap-1">
        <h3 ref={title} tabIndex={-1} id={`${team.id}-network`} className="text-sm font-medium outline-none">
          Rede do time
        </h3>
        <p className="max-w-[65ch] text-sm text-muted-foreground">
          Destinos que as sandboxes deste time alcançam, além dos da organização. As pessoais dos membros não alcançam,
          e a lista de um blueprint pode fechar algum.
        </p>
      </div>
      {network.isPending && <Skeleton className="h-16 w-full max-w-2xl" />}
      {network.isError && !network.data && (
        <LoadError what="a rede do time" error={network.error} onRetry={() => void network.refetch()} />
      )}
      {empty && (
        <p className="max-w-[65ch] text-sm text-muted-foreground">
          Nenhum destino próprio. As sandboxes do time usam os da organização.
        </p>
      )}
      {network.data && !empty && (
        <ul
          aria-label={`Destinos do time ${team.name}`}
          className="flex max-w-2xl flex-col divide-y divide-border border-y border-border"
        >
          {network.data.hosts.map((h) => (
            <li key={h.host} className="flex min-h-8 items-center gap-3 py-1.5">
              <div className="flex min-w-0 flex-col gap-0.5">
                <span className="font-mono text-sm break-all">{h.host}</span>
                <span className="flex items-center gap-1 text-xs text-muted-foreground">
                  <CircleCheckIcon aria-hidden className="size-3.5 shrink-0" />
                  Liberado {h.expiresAt ? `até ${day(h.expiresAt)}` : "sem prazo"}
                </span>
              </div>
              {manages && <RevokeButton team={team} host={h.host} onDone={focusTitle} />}
            </li>
          ))}
          {waiting.map((host) => (
            <li key={`waiting ${host}`} className="flex min-h-8 flex-col justify-center gap-0.5 py-1.5">
              <span className="font-mono text-sm break-all">{host}</span>
              <span className="flex items-center gap-1 text-xs text-muted-foreground">
                <ClockIcon aria-hidden className="size-3.5 shrink-0" />
                Aguardando quem administra
              </span>
            </li>
          ))}
        </ul>
      )}
      {allows(team, "team:network_request") && (
        <>
          {asking ? (
            <RequestHost
              targets={[{ teamId: team.id, name: team.name }]}
              onClose={() => {
                setAsking(false)
                focusTitle()
              }}
            />
          ) : (
            <Button
              variant="outline"
              size="sm"
              className="self-start pointer-coarse:h-11"
              onClick={() => setAsking(true)}
            >
              <PlusIcon data-icon="inline-start" />
              Pedir destino
            </Button>
          )}
          <MyRequests teamId={team.id} onDone={focusTitle} />
        </>
      )}
    </section>
  )
}

function RevokeButton({ team, host, onDone }: { team: Team; host: string; onDone: () => void }) {
  const queryClient = useQueryClient()
  const revoke = useMutation({
    mutationFn: () => api.revokeTeamHost(team.id, host),
    onSuccess: onDone,
    onSettled: () => queryClient.invalidateQueries({ queryKey: queryKeys.network }),
    onError: toastError("Não foi possível encerrar a liberação"),
  })
  return (
    <ConfirmDeleteButton
      label={`Encerrar ${host} no time ${team.name}`}
      title={`Encerrar o acesso a ${host}?`}
      description={`As sandboxes do time ${team.name} deixam de alcançar este destino em até 20 segundos, inclusive nas conexões abertas.`}
      confirmLabel="Encerrar"
      className="ml-auto shrink-0"
      disabled={revoke.isPending}
      onConfirm={() => revoke.mutate()}
    />
  )
}

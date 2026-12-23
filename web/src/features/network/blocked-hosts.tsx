import { useRef, useState } from "react"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { CircleCheckIcon, CircleSlashIcon, ClockIcon, GlobeLockIcon } from "lucide-react"
import { toast } from "sonner"

import { Button } from "@/components/ui/button"
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog"
import { DropdownMenuItem } from "@/components/ui/dropdown-menu"
import { Skeleton } from "@/components/ui/skeleton"
import { LoadError } from "@/features/settings/load-error"
import type { SandboxView } from "@/features/sessions/model"
import { api, type NetworkRequest, type SandboxBlock, type SandboxNetwork } from "@/lib/api"
import { allows } from "@/lib/permissions"
import { queryKeys } from "@/lib/query-keys"
import { formatRelative } from "@/lib/session-status"
import { toastError } from "@/lib/toast-error"
import { RequestHost } from "./request-host"

const REFRESH_MS = 30_000

function useSandboxNetwork(sandbox: SandboxView, enabled = true) {
  return useQuery({
    queryKey: queryKeys.sandboxNetwork(sandbox.id),
    queryFn: () => api.getSandboxNetwork(sandbox.id),
    enabled: enabled && allows(sandbox, "sandbox:network"),
    refetchInterval: REFRESH_MS,
  })
}

const refused = (n: number) => (n === 1 ? "1 destino recusado" : `${n} destinos recusados`)

/** Avisa o dono do que a rede recusou à sandbox; sem nada recusado, não aparece. */
export function BlockedHostsNotice({ sandbox }: { sandbox: SandboxView }) {
  const [open, setOpen] = useState(false)
  const { data } = useSandboxNetwork(sandbox)
  const count = data?.blocks.length ?? 0
  if (count === 0 && !open) return null
  return (
    <>
      <Button
        variant="ghost"
        size="sm"
        className="mx-1 justify-start gap-1.5 self-start px-1.5 text-xs font-normal text-muted-foreground pointer-coarse:h-11"
        aria-label={`${refused(count)} em ${sandbox.label}`}
        onClick={() => setOpen(true)}
      >
        <GlobeLockIcon aria-hidden data-icon="inline-start" />
        {refused(count)}
      </Button>
      <BlockedHostsDialog sandbox={sandbox} open={open} onOpenChange={setOpen} />
    </>
  )
}

/** A linha do menu da sandbox. */
export function BlockedHostsItem({ sandbox, onSelect }: { sandbox: SandboxView; onSelect: () => void }) {
  const { data } = useSandboxNetwork(sandbox)
  const count = data?.blocks.length ?? 0
  return (
    <DropdownMenuItem onClick={onSelect}>
      <GlobeLockIcon />
      Destinos recusados
      {count > 0 && <span className="ml-auto text-xs text-muted-foreground">{count}</span>}
    </DropdownMenuItem>
  )
}

/** O que a rede recusou à sandbox nos últimos dias, com o próximo passo de cada destino. */
export function BlockedHostsDialog({
  sandbox,
  open,
  onOpenChange,
}: {
  sandbox: SandboxView
  open: boolean
  onOpenChange: (open: boolean) => void
}) {
  const network = useSandboxNetwork(sandbox, open)
  const title = useRef<HTMLHeadingElement>(null)
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="max-h-[85dvh] overflow-y-auto">
        <DialogHeader>
          <DialogTitle ref={title} tabIndex={-1} className="outline-none">
            Destinos recusados
          </DialogTitle>
          <DialogDescription>
            O que a rede recusou a <span className="break-words">{sandbox.label}</span> nos últimos 7 dias e continua
            fora do alcance dela.
          </DialogDescription>
        </DialogHeader>
        {network.isPending && <Skeleton className="h-20 w-full" />}
        {network.isError && !network.data && (
          <LoadError what="os destinos recusados" error={network.error} onRetry={() => void network.refetch()} />
        )}
        {network.data?.blocks.length === 0 && <p className="text-sm">Nenhum destino recusado.</p>}
        {!!network.data?.blocks.length && (
          <ul aria-label="Destinos recusados" className="flex flex-col divide-y divide-border border-y border-border">
            {network.data.blocks.map((block) => (
              <BlockRow
                key={block.host}
                block={block}
                network={network.data}
                onDone={() => title.current?.focus()} // o botão que tinha o foco some
              />
            ))}
          </ul>
        )}
        {network.data && <MyRequests blueprintId={network.data.blueprintId} onDone={() => title.current?.focus()} />}
      </DialogContent>
    </Dialog>
  )
}

function explain(block: SandboxBlock, blueprint: string): string {
  switch (block.next) {
    case "ask":
      return "A lista deste blueprint não inclui este destino. Fale com quem cuida dele."
    case "include":
      return `A organização libera, mas a lista do blueprint ${blueprint} não inclui.`
    case "pending":
      return "Aguardando quem administra."
    case "request":
      return "A organização não libera este destino."
    case "none":
      if (block.cause === "wildcard")
        return "Este nome aponta para a rede interna e só está liberado por um curinga. Se for um serviço da sua empresa, quem administra pode liberar o nome completo em Configurações → Rede."
      if (block.cause === "address")
        return "Este nome aponta para a rede interna, que as sandboxes não alcançam. Pedir liberação não resolve: fale com quem administra."
      return block.cause === "limit"
        ? "Esta sandbox veio de outro blueprint e guarda o alcance que tinha lá. Para usar este destino, crie uma sandbox nova."
        : "A organização não libera este destino, e você não usa mais o blueprint desta sandbox."
  }
}

function BlockRow({ block, network, onDone }: { block: SandboxBlock; network: SandboxNetwork; onDone: () => void }) {
  const [asking, setAsking] = useState(false)
  const include = useIncludeHost(network.blueprintId, onDone)
  return (
    <li className="flex flex-col gap-1.5 py-2.5">
      <span className="font-mono text-sm break-all">{block.host}</span>
      <p className="flex gap-1.5 text-sm text-pretty text-muted-foreground">
        {block.next === "pending" && <ClockIcon aria-hidden className="mt-0.5 size-3.5 shrink-0" />}
        <span>{explain(block, network.blueprint)}</span>
      </p>
      <p className="text-xs text-muted-foreground">
        {block.count === 1 ? "1 tentativa" : `${block.count} tentativas`}, a última{" "}
        {formatRelative(new Date(block.lastAt), new Date())}
      </p>
      {block.next === "request" && !asking && (
        <Button
          variant="outline"
          size="sm"
          className="self-start pointer-coarse:h-11"
          aria-label={`Pedir liberação de ${block.host}`}
          onClick={() => setAsking(true)}
        >
          Pedir liberação
        </Button>
      )}
      {block.next === "include" && (
        <Button
          variant="outline"
          size="sm"
          className="self-start pointer-coarse:h-11"
          aria-label={`Incluir ${block.host} na lista`}
          disabled={include.isPending}
          onClick={() => include.mutate(block.host)}
        >
          Incluir na lista
        </Button>
      )}
      {asking && (
        <RequestHost
          blueprintId={network.blueprintId}
          blueprint={network.blueprint}
          host={block.host}
          onClose={() => {
            setAsking(false)
            onDone()
          }}
        />
      )}
    </li>
  )
}

/** Inclui na lista do blueprint um destino que a organização já libera. */
function useIncludeHost(blueprintId: string, onDone: () => void) {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: async (host: string) => {
      const now = await api.getBlueprintNetwork(blueprintId)
      // Outra pessoa tirou a lista: gravar criaria uma com um só destino e fecharia os outros.
      if (!now.restricted) return now
      return api.setBlueprintNetwork(blueprintId, {
        hosts: [...now.hosts.map((h) => h.host), host],
        revision: now.revision,
      })
    },
    onSuccess: async (view, host) => {
      queryClient.setQueryData(queryKeys.blueprintNetwork(blueprintId), view)
      if (view.restricted) {
        toast.success(`${host} incluído na lista`, {
          description: "Vale para todas as sandboxes do blueprint, em até 20 segundos.",
        })
      } else {
        toast.success(`${host} já está liberado`, {
          description: "O blueprint não tem mais uma lista própria e usa os destinos da organização.",
        })
      }
      onDone()
      await queryClient.invalidateQueries({ queryKey: queryKeys.sandboxNetworks })
    },
    onError: toastError("Não foi possível incluir o destino"),
  })
}

/** Os pedidos da pessoa para o blueprint, com a resposta de cada um. */
function MyRequests({ blueprintId, onDone }: { blueprintId: string; onDone: () => void }) {
  const queryClient = useQueryClient()
  const requests = useQuery({ queryKey: queryKeys.networkRequests, queryFn: () => api.listNetworkRequests() })
  const withdraw = useMutation({
    mutationFn: (id: string) => api.withdrawNetworkRequest(id),
    onSuccess: async () => {
      onDone()
      await Promise.all([
        queryClient.invalidateQueries({ queryKey: queryKeys.network }),
        queryClient.invalidateQueries({ queryKey: queryKeys.blueprintNetwork(blueprintId) }),
        queryClient.invalidateQueries({ queryKey: queryKeys.sandboxNetworks }),
      ])
    },
    onError: toastError("Não foi possível retirar o pedido"),
  })
  const mine = requests.data?.filter((r) => r.mine && r.blueprintId === blueprintId) ?? []
  if (mine.length === 0) return null
  return (
    <section className="flex flex-col gap-2">
      <h3 className="text-sm font-medium">Seus pedidos neste blueprint</h3>
      <ul aria-label="Seus pedidos" className="flex flex-col divide-y divide-border border-y border-border">
        {mine.map((r) => (
          <li key={r.id} className="flex items-center gap-3 py-2">
            <div className="flex min-w-0 flex-col gap-0.5">
              <span className="font-mono text-sm break-all">{r.host}</span>
              <Answer request={r} />
            </div>
            {r.status === "pending" && (
              <Button
                variant="ghost"
                size="sm"
                className="ml-auto shrink-0 pointer-coarse:h-11"
                aria-label={`Retirar o pedido de ${r.host}`}
                disabled={withdraw.isPending}
                onClick={() => withdraw.mutate(r.id)}
              >
                Retirar
              </Button>
            )}
          </li>
        ))}
      </ul>
    </section>
  )
}

function Answer({ request: r }: { request: NetworkRequest }) {
  const Icon = r.status === "approved" ? CircleCheckIcon : r.status === "pending" ? ClockIcon : CircleSlashIcon
  const text = {
    pending: "Aguardando quem administra",
    approved: r.outsideList ? "Aprovado, mas fora da lista deste blueprint" : "Aprovado",
    rejected: "Recusado",
    expired: "Venceu sem resposta",
  }[r.status]
  return (
    <span className="flex gap-1 text-xs text-muted-foreground">
      <Icon aria-hidden className="mt-px size-3.5 shrink-0" />
      <span className="break-words">
        {text}
        {r.note && `: ${r.note}`}
      </span>
    </span>
  )
}

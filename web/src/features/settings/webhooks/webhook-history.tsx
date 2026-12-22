import { useMutation, useQueryClient } from "@tanstack/react-query"
import {
  BanIcon,
  CheckIcon,
  ChevronRightIcon,
  CircleXIcon,
  ClockIcon,
  RotateCwIcon,
  type LucideIcon,
} from "lucide-react"
import { toast } from "sonner"

import { Button } from "@/components/ui/button"
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from "@/components/ui/collapsible"
import { Skeleton } from "@/components/ui/skeleton"
import { api, type Webhook, type WebhookDelivery } from "@/lib/api"
import { queryKeys } from "@/lib/query-keys"
import { formatRelative } from "@/lib/session-status"
import { toastError } from "@/lib/toast-error"
import { usePages } from "@/lib/use-pages"
import { cn } from "@/lib/utils"
import { deliveryOutcome, eventLabel, prettyBody } from "@/lib/webhooks"
import { LoadError } from "../load-error"
import { LoadMore } from "../load-more"

const STATUS: Record<WebhookDelivery["status"], { icon: LucideIcon; label: string; className?: string }> = {
  pending: { icon: ClockIcon, label: "na fila" },
  delivered: { icon: CheckIcon, label: "entregue", className: "text-success" },
  failed: { icon: CircleXIcon, label: "falhou", className: "text-destructive" },
  discarded: { icon: BanIcon, label: "descartado" },
}

const WHEN = new Intl.DateTimeFormat("pt-BR", { dateStyle: "short", timeStyle: "medium" })

/** O que foi enviado nos últimos 7 dias, com o corpo e o reenvio de cada aviso. */
export function WebhookHistory({ webhook }: { webhook: Webhook }) {
  const list = usePages(
    queryKeys.webhookDeliveries(webhook.id),
    (cursor) => api.listWebhookDeliveries(webhook.id, cursor),
    5000
  )
  return (
    <section aria-label={`Histórico de ${webhook.name}`} className="flex flex-col gap-2">
      <h4 className="text-xs font-medium text-muted-foreground">Últimos 7 dias</h4>
      {list.isPending && <Skeleton className="h-8 w-full" />}
      {list.isError && !list.items && (
        <LoadError what="o histórico" error={list.error} onRetry={() => void list.refetch()} />
      )}
      {list.items?.length === 0 && (
        <p className="text-sm text-muted-foreground">Nada enviado. Envie um teste para conferir o destino.</p>
      )}
      {!!list.items?.length && (
        <ul className="flex flex-col divide-y divide-border border-y border-border">
          {list.items.map((d) => (
            <DeliveryRow key={d.id} webhook={webhook} delivery={d} />
          ))}
        </ul>
      )}
      <LoadMore list={list} label="Ver avisos mais antigos" />
    </section>
  )
}

function DeliveryRow({ webhook, delivery }: { webhook: Webhook; delivery: WebhookDelivery }) {
  const { icon: Icon, label, className } = STATUS[delivery.status]
  const outcome = deliveryOutcome(delivery)
  const retrying = delivery.status === "pending" && delivery.attempts > 0
  return (
    <li>
      <Collapsible>
        <CollapsibleTrigger className="group flex w-full items-center gap-2 rounded-md py-1.5 text-left text-sm outline-none hover:bg-muted/50 focus-visible:ring-3 focus-visible:ring-ring/50 pointer-coarse:min-h-11">
          <ChevronRightIcon
            aria-hidden
            className="size-3.5 shrink-0 text-muted-foreground transition-transform group-data-panel-open:rotate-90 motion-reduce:transition-none"
          />
          <span className="flex min-w-0 flex-1 flex-wrap items-center gap-x-3 gap-y-0.5">
            <span className="flex w-32 shrink-0 items-center gap-1.5 text-xs">
              <Icon aria-hidden className={cn("size-3.5 shrink-0 text-muted-foreground", className)} />
              {retrying ? "tentando de novo" : label}
            </span>
            <span className="min-w-0 truncate">{eventLabel(delivery.type)}</span>
            {outcome && <span className="min-w-0 text-xs text-muted-foreground">{outcome}</span>}
          </span>
          <span className="shrink-0 pr-1 text-xs text-muted-foreground tabular-nums">
            {formatRelative(new Date(delivery.createdAt), new Date())}
          </span>
        </CollapsibleTrigger>
        <CollapsibleContent>
          <DeliveryDetails webhook={webhook} delivery={delivery} />
        </CollapsibleContent>
      </Collapsible>
    </li>
  )
}

/** Por que não há corpo a mostrar. */
function missingBody({ status, lastAttemptAt }: WebhookDelivery): string {
  if (status !== "discarded" && lastAttemptAt) {
    return "O conteúdo só aparece para quem ainda tem acesso ao que este webhook acompanha."
  }
  return status === "pending" ? "Ainda não saiu." : "Este aviso não chegou a sair, e o conteúdo dele não foi guardado."
}

function DeliveryDetails({ webhook, delivery }: { webhook: Webhook; delivery: WebhookDelivery }) {
  const queryClient = useQueryClient()
  const resend = useMutation({
    mutationFn: () => api.resendWebhookDelivery(webhook.id, delivery.id),
    onSuccess: () => {
      toast.success("Reenvio a caminho", { description: "Vai com o mesmo id do aviso original." })
      return queryClient.invalidateQueries({ queryKey: queryKeys.webhooks })
    },
    onError: toastError("Não foi possível reenviar"),
  })
  const waiting = delivery.status === "pending"
  return (
    <div className="flex min-w-0 flex-col items-start gap-2 pt-1 pb-3 pl-[22px]">
      <p className="text-xs text-muted-foreground">
        {WHEN.format(new Date(delivery.createdAt))} · <span className="font-mono break-all">{delivery.eventId}</span>
        {waiting &&
          delivery.nextAttemptAt &&
          ` · próxima tentativa em ${WHEN.format(new Date(delivery.nextAttemptAt))}`}
      </p>
      {delivery.body ? (
        <pre
          tabIndex={0}
          aria-label="Corpo enviado"
          className="max-h-72 w-full overflow-auto rounded-md bg-muted p-3 font-mono text-xs outline-none focus-visible:ring-3 focus-visible:ring-ring/50"
        >
          {prettyBody(delivery.body)}
        </pre>
      ) : (
        <p className="text-sm text-muted-foreground">{missingBody(delivery)}</p>
      )}
      {delivery.body && !waiting && (
        <Button
          variant="outline"
          size="sm"
          className="pointer-coarse:h-11"
          disabled={resend.isPending || webhook.state !== "active" || !!webhook.blocked}
          onClick={() => resend.mutate()}
        >
          <RotateCwIcon data-icon="inline-start" />
          Reenviar
        </Button>
      )}
    </div>
  )
}

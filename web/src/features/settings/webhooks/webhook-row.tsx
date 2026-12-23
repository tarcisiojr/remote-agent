import { useState, type ReactNode } from "react"
import { useMutation, useQueryClient } from "@tanstack/react-query"
import {
  CheckIcon,
  ChevronRightIcon,
  CircleDashedIcon,
  CircleOffIcon,
  CircleXIcon,
  KeyRoundIcon,
  PauseIcon,
  PencilIcon,
  PlayIcon,
  SendIcon,
  Trash2Icon,
  TriangleAlertIcon,
  type LucideIcon,
} from "lucide-react"
import { toast } from "sonner"

import { Button } from "@/components/ui/button"
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from "@/components/ui/collapsible"
import { useMe } from "@/features/auth/auth-gate"
import { api, type Webhook, type WebhookPolicy } from "@/lib/api"
import { allows } from "@/lib/permissions"
import { queryKeys } from "@/lib/query-keys"
import { toastError } from "@/lib/toast-error"
import { cn } from "@/lib/utils"
import {
  AUDIT_EVENT,
  auditGap,
  eventCount,
  eventLabel,
  scopeLabel,
  webhookHealth,
  type WebhookHealth,
} from "@/lib/webhooks"
import { ConfirmDeleteButton } from "../confirm-delete-button"
import { DuplicateButton } from "../duplicate/row-menu"
import { WebhookForm } from "./webhook-form"
import { WebhookHistory } from "./webhook-history"

const HEALTH: Record<WebhookHealth, { icon: LucideIcon; className?: string }> = {
  ok: { icon: CheckIcon, className: "text-success" },
  new: { icon: CircleDashedIcon },
  failing: { icon: TriangleAlertIcon, className: "text-warning" },
  stopped: { icon: CircleXIcon, className: "text-destructive" },
  paused: { icon: PauseIcon },
  blocked: { icon: CircleOffIcon },
}

interface WebhookRowProps {
  webhook: Webhook
  policy: WebhookPolicy
  onSecret: (secret: string) => void
  /** Sem ele, a organização desligou os webhooks e não há como criar outro. */
  onDuplicate?: (from: HTMLElement) => void
}

/** Um webhook, com a saúde à vista; quem o edita abre as ações e o histórico. */
export function WebhookRow({ webhook, policy, onSecret, onDuplicate }: WebhookRowProps) {
  if (!allows(webhook, "webhook:edit")) {
    return (
      <li className="flex items-center gap-2 py-2 pl-6">
        <Summary webhook={webhook} />
        {allows(webhook, "webhook:delete") && <DeleteWebhook webhook={webhook} />}
      </li>
    )
  }
  return (
    <li>
      <Collapsible>
        <CollapsibleTrigger className="group flex w-full items-center gap-2 rounded-md py-2 text-left outline-none hover:bg-muted/50 focus-visible:ring-3 focus-visible:ring-ring/50 pointer-coarse:min-h-11">
          <ChevronRightIcon
            aria-hidden
            className="size-4 shrink-0 text-muted-foreground transition-transform group-data-panel-open:rotate-90 motion-reduce:transition-none"
          />
          <Summary webhook={webhook} />
        </CollapsibleTrigger>
        <CollapsibleContent>
          <Details webhook={webhook} policy={policy} onSecret={onSecret} onDuplicate={onDuplicate} />
        </CollapsibleContent>
      </Collapsible>
    </li>
  )
}

function Summary({ webhook }: { webhook: Webhook }) {
  const me = useMe()
  const { health, text } = webhookHealth(webhook)
  const { icon: Icon, className } = HEALTH[health]
  const gap = auditGap(webhook)
  const about = [
    webhook.ownerId !== me.id && `de ${webhook.owner}`,
    webhook.scope === "personal" && webhook.ownerId === me.id ? "seus recursos" : scopeLabel(webhook, me),
    eventCount(webhook.events, webhook.scope),
  ].filter(Boolean)
  return (
    <span className="flex min-w-0 flex-1 flex-col gap-0.5 pr-1">
      <span className="flex min-w-0 flex-wrap items-center gap-x-3 gap-y-0.5">
        <span className="min-w-0 truncate text-sm font-medium">{webhook.name}</span>
        <span className="flex shrink-0 items-center gap-1.5 text-xs">
          <Icon aria-hidden className={cn("size-3.5 shrink-0 text-muted-foreground", className)} />
          {text}
        </span>
        {gap?.text && (
          <span className="flex items-start gap-1.5 text-xs">
            <TriangleAlertIcon aria-hidden className="mt-px size-3.5 shrink-0 text-warning" />
            {gap.text}
          </span>
        )}
      </span>
      <span className="text-xs break-words text-muted-foreground">
        <span className="font-mono">{webhook.host}</span> · {about.join(" · ")}
      </span>
    </span>
  )
}

function Details({ webhook, policy, onSecret, onDuplicate }: WebhookRowProps) {
  const queryClient = useQueryClient()
  const [editing, setEditing] = useState(false)
  const refresh = () => queryClient.invalidateQueries({ queryKey: queryKeys.webhooks })
  const active = webhook.state === "active"
  const ping = useMutation({
    mutationFn: () => api.pingWebhook(webhook.id),
    onSuccess: () => {
      toast.success("Teste a caminho", { description: "O resultado aparece no histórico." })
      return refresh()
    },
    onError: toastError("Não foi possível enviar o teste"),
  })
  const toggle = useMutation({
    mutationFn: () => api.updateWebhook(webhook.id, { state: active ? "paused" : "active" }),
    onSuccess: refresh,
    onError: toastError(active ? "Não foi possível pausar" : "Não foi possível ligar"),
  })
  const rotate = useMutation({
    mutationFn: () => api.rotateWebhookSecret(webhook.id),
    onSuccess: ({ secret }) => onSecret(secret),
    onError: toastError("Não foi possível trocar o segredo"),
  })
  if (editing) {
    return (
      <div className="pt-2 pb-5 pl-6">
        <WebhookForm
          policy={policy}
          webhook={webhook}
          onCancel={() => setEditing(false)}
          onSaved={() => setEditing(false)}
        />
      </div>
    )
  }
  const { help } = webhookHealth(webhook)
  const gap = auditGap(webhook)
  return (
    <div className="flex flex-col gap-4 pt-1 pb-5 pl-6">
      {help && <p className="max-w-[65ch] text-sm">{help}</p>}
      {gap && <p className="max-w-[65ch] text-sm">{gap.help}</p>}
      <dl className="grid grid-cols-[auto_1fr] gap-x-4 gap-y-1 text-xs">
        <Fact label="Endereço">
          <span className="font-mono break-all">{webhook.url}</span>
        </Fact>
        <Fact label="Avisa quando">{webhook.events.map(eventLabel).join(", ")}</Fact>
      </dl>
      <div className="-ml-2 flex flex-wrap items-center gap-1">
        <ActionButton
          icon={SendIcon}
          disabled={!active || !!webhook.blocked || ping.isPending}
          onClick={() => ping.mutate()}
        >
          Enviar teste
        </ActionButton>
        <ActionButton icon={active ? PauseIcon : PlayIcon} disabled={toggle.isPending} onClick={() => toggle.mutate()}>
          {active ? "Pausar" : "Ligar"}
        </ActionButton>
        <ActionButton icon={PencilIcon} onClick={() => setEditing(true)}>
          Editar
        </ActionButton>
        {onDuplicate && <DuplicateButton text name={webhook.name} onDuplicate={onDuplicate} />}
        <ConfirmDeleteButton
          label={`Trocar o segredo de ${webhook.name}`}
          title={`Trocar o segredo de ${webhook.name}?`}
          description="O segredo novo aparece uma vez. O antigo continua valendo por 24 horas, para você trocá-lo no seu programa."
          confirmLabel="Trocar segredo"
          icon={<KeyRoundIcon data-icon="inline-start" />}
          text="Trocar segredo"
          className=""
          disabled={rotate.isPending}
          onConfirm={() => rotate.mutate()}
        />
        <DeleteWebhook webhook={webhook} text="Apagar" />
      </div>
      <WebhookHistory webhook={webhook} />
    </div>
  )
}

function Fact({ label, children }: { label: string; children: ReactNode }) {
  return (
    <>
      <dt className="text-muted-foreground">{label}</dt>
      <dd className="min-w-0">{children}</dd>
    </>
  )
}

function ActionButton({
  icon: Icon,
  children,
  ...props
}: {
  icon: LucideIcon
  children: ReactNode
  disabled?: boolean
  onClick: () => void
}) {
  return (
    <Button variant="ghost" size="sm" className="pointer-coarse:h-11" {...props}>
      <Icon data-icon="inline-start" />
      {children}
    </Button>
  )
}

function DeleteWebhook({ webhook, text }: { webhook: Webhook; text?: string }) {
  const queryClient = useQueryClient()
  const remove = useMutation({
    mutationFn: () => api.deleteWebhook(webhook.id),
    onSuccess: () => {
      toast.success(`Webhook ${webhook.name} apagado`)
      return queryClient.invalidateQueries({ queryKey: queryKeys.webhooks })
    },
    onError: toastError("Não foi possível apagar"),
  })
  return (
    <ConfirmDeleteButton
      label={`Apagar ${webhook.name}`}
      title={`Apagar ${webhook.name}?`}
      description={`O destino para de receber avisos na hora, e o histórico vai junto. Não dá para desfazer.${
        webhook.events.includes(AUDIT_EVENT)
          ? " Os registros da auditoria que já esperavam ainda saem, com o desta exclusão."
          : ""
      }`}
      confirmLabel="Apagar"
      icon={<Trash2Icon data-icon={text && "inline-start"} />}
      text={text}
      className={text ? "" : undefined}
      disabled={remove.isPending}
      onConfirm={() => remove.mutate()}
    />
  )
}

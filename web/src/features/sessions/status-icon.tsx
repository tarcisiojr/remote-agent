import { CircleDashedIcon, CircleDotIcon, CircleIcon } from "lucide-react"

import { cn } from "@/lib/utils"
import { STATUS_LABEL, type SessionStatus } from "@/lib/session-status"

const ICONS = {
  active: CircleDotIcon,
  idle: CircleIcon,
  stale: CircleDashedIcon,
} satisfies Record<SessionStatus, typeof CircleIcon>

/**
 * Ícone de status com forma distinta por estado (nunca só cor).
 * O texto do status vai junto em `sr-only` quando não estiver visível ao lado.
 */
export function StatusIcon({ status, className }: { status: SessionStatus; className?: string }) {
  const Icon = ICONS[status]
  return (
    <>
      <Icon
        aria-hidden
        className={cn("size-3.5 shrink-0", status === "active" ? "text-success" : "text-muted-foreground", className)}
      />
      <span className="sr-only">{STATUS_LABEL[status]}</span>
    </>
  )
}

/** Marca de saída nova não vista: ponto âmbar com texto para leitores de tela. */
export function UnseenMark() {
  return (
    <>
      <span aria-hidden className="size-1.5 shrink-0 rounded-full bg-primary" />
      <span className="sr-only">saída nova</span>
    </>
  )
}

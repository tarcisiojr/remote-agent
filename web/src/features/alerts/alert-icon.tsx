import {
  CircleCheckIcon,
  ListChecksIcon,
  MessageCircleQuestionIcon,
  MessageSquarePlusIcon,
  OctagonXIcon,
  ShieldQuestionIcon,
} from "lucide-react"

import { ALERT_LABEL, type AlertKind } from "@/lib/session-alert"
import { cn } from "@/lib/utils"

const ICONS = {
  approval: ShieldQuestionIcon,
  question: MessageCircleQuestionIcon,
  plan: ListChecksIcon,
  error: OctagonXIcon,
  done: CircleCheckIcon,
  suggestion: MessageSquarePlusIcon,
} satisfies Record<AlertKind, typeof OctagonXIcon>

const COLORS: Partial<Record<AlertKind, string>> = { error: "text-destructive", done: "text-success" }

/** Ícone do motivo do alerta, com forma distinta por motivo (nunca só cor). */
export function AlertIcon({ kind, className }: { kind: AlertKind; className?: string }) {
  const Icon = ICONS[kind]
  return (
    <>
      <Icon aria-hidden className={cn("size-3.5 shrink-0", COLORS[kind] ?? "text-primary", className)} />
      <span className="sr-only">{ALERT_LABEL[kind]}</span>
    </>
  )
}

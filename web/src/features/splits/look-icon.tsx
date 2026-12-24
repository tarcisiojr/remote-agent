import { BanIcon, CircleCheckIcon, ClockIcon, MessageCircleQuestionIcon, OctagonXIcon } from "lucide-react"

import { Spinner } from "@/components/ui/spinner"
import { cn } from "@/lib/utils"
import type { Look } from "./model"

const ICONS = {
  ask: [MessageCircleQuestionIcon, "text-warning"],
  wait: [ClockIcon, "text-muted-foreground"],
  done: [CircleCheckIcon, "text-success"],
  failed: [OctagonXIcon, "text-destructive"],
  off: [BanIcon, "text-muted-foreground"],
} as const satisfies Record<Exclude<Look, "work">, unknown>

/** O ícone de um estado, sempre com o texto dele ao lado. */
export function LookIcon({ look, className }: { look: Look; className?: string }) {
  if (look === "work")
    return <Spinner aria-hidden className={cn("size-3.5 shrink-0 text-muted-foreground", className)} />
  const [Icon, tone] = ICONS[look]
  return <Icon aria-hidden className={cn("size-3.5 shrink-0", tone, className)} />
}

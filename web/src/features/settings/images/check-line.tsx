import {
  CircleCheckIcon,
  CircleHelpIcon,
  ClockIcon,
  OctagonXIcon,
  TriangleAlertIcon,
  type LucideIcon,
} from "lucide-react"

import type { ImageCheck } from "@/lib/api"
import { summarize, type CheckSummary } from "@/lib/image-check"

const ICONS: Record<CheckSummary["tone"], LucideIcon> = {
  blocked: OctagonXIcon,
  warning: TriangleAlertIcon,
  unknown: CircleHelpIcon,
  waiting: ClockIcon,
  clear: CircleCheckIcon,
}

/** O resultado da verificação de uma imagem, em uma linha. */
export function CheckLine({ check }: { check: ImageCheck }) {
  const { tone, text, when } = summarize(check)
  const Icon = ICONS[tone]
  return (
    <p className="flex gap-1.5 text-xs text-muted-foreground">
      <Icon aria-hidden className={`mt-px size-3.5 shrink-0 ${tone === "blocked" ? "text-destructive" : ""}`} />
      <span className="min-w-0">
        <span className={tone === "blocked" ? "text-destructive" : "text-foreground"}>{text}.</span> {when}
      </span>
    </p>
  )
}

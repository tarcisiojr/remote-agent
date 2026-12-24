import {
  CircleDashedIcon,
  CircleDotIcon,
  CircleIcon,
  VideoIcon,
  OctagonXIcon,
  PauseIcon,
  TerminalSquareIcon,
} from "lucide-react"

import { Spinner } from "@/components/ui/spinner"
import { isBusy } from "@/lib/sandbox-state"
import { cn } from "@/lib/utils"
import { STATUS_LABEL, type SessionStatus } from "@/lib/session-status"
import type { SandboxView } from "./model"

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

/** Ícone do estado da sandbox, sempre ao lado do texto de `sandboxStatusText`. */
export function SandboxStateIcon({ sandbox }: { sandbox: Pick<SandboxView, "state" | "connected"> }) {
  if (isBusy(sandbox.state) || (sandbox.state === "running" && !sandbox.connected)) {
    return <Spinner aria-hidden className="size-3 shrink-0" />
  }
  const Icon = { suspended: PauseIcon, failed: OctagonXIcon }[sandbox.state as string] ?? TerminalSquareIcon
  return <Icon aria-hidden className={cn("size-3 shrink-0", sandbox.state === "failed" && "text-destructive")} />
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

/** Marca da sessão que está sendo gravada. */
export function RecordingMark() {
  return (
    <span className="inline-flex shrink-0 text-destructive" title="Gravando">
      <VideoIcon aria-hidden className="size-3.5" />
      <span className="sr-only">gravando</span>
    </span>
  )
}

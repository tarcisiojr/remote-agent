import { ServerOffIcon, TerminalSquareIcon } from "lucide-react"

import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert"
import { Badge } from "@/components/ui/badge"
import { Button } from "@/components/ui/button"
import { Empty, EmptyDescription, EmptyHeader, EmptyMedia, EmptyTitle } from "@/components/ui/empty"
import { Skeleton } from "@/components/ui/skeleton"
import { AlertIcon } from "@/features/alerts/alert-icon"
import { ALERT_LABEL } from "@/lib/session-alert"
import { useMe } from "@/features/auth/auth-gate"
import { allows } from "@/lib/permissions"
import { formatRelative, STATUS_LABEL } from "@/lib/session-status"
import type { SandboxView, SessionView } from "./model"
import { canOpenSessions, sessionsByActivity } from "./model"
import { RecordingMark, StatusIcon } from "./status-icon"

interface OverviewProps {
  sandboxes: SandboxView[]
  loading: boolean
  error: Error | null
  now: Date
  onOpen: (session: SessionView) => void
  onRetry: () => void
}

/** Todas as sessões em linhas compactas: as que esperam a pessoa vêm primeiro. */
export function Overview({ sandboxes, loading, error, now, onOpen, onRetry }: OverviewProps) {
  const creates = allows(useMe(), "agents:use")
  if (loading) {
    return <OverviewSkeleton />
  }
  if (error) {
    return (
      <div className="p-4">
        <Alert variant="destructive">
          <ServerOffIcon />
          <AlertTitle>Não foi possível falar com a plataforma</AlertTitle>
          <AlertDescription className="flex flex-col items-start gap-2">
            {error.message} A lista tenta atualizar sozinha a cada 2 s.
            <Button size="sm" variant="outline" onClick={onRetry}>
              Tentar agora
            </Button>
          </AlertDescription>
        </Alert>
      </div>
    )
  }
  if (sandboxes.length === 0) {
    return (
      <Empty className="h-full">
        <EmptyHeader>
          <EmptyMedia variant="icon">
            <ServerOffIcon />
          </EmptyMedia>
          <EmptyTitle>{creates ? "Nenhuma sandbox ainda" : "Nenhuma sandbox para ver"}</EmptyTitle>
          <EmptyDescription>
            {creates ? (
              <>
                Crie uma em <strong className="font-medium">Nova sandbox</strong>, na barra lateral: escolha o blueprint
                e, se quiser, o repositório para clonar.
              </>
            ) : (
              "Sua conta não cria sandboxes. As dos seus times aparecem aqui, e a auditoria fica em Configurações."
            )}
          </EmptyDescription>
        </EmptyHeader>
      </Empty>
    )
  }

  const sessions = sessionsByActivity(sandboxes)
  if (sessions.length === 0) {
    return (
      <Empty className="h-full">
        <EmptyHeader>
          <EmptyMedia variant="icon">
            <TerminalSquareIcon />
          </EmptyMedia>
          <EmptyTitle>Nenhuma sessão aberta</EmptyTitle>
          <EmptyDescription>{noSessionHint(sandboxes, creates)}</EmptyDescription>
        </EmptyHeader>
      </Empty>
    )
  }

  return (
    <div className="flex flex-col">
      <Summary sessions={sessions} />
      <ul className="flex flex-col divide-y divide-border border-y border-border">
        {sessions.map((s) => (
          <li key={s.key}>
            <OverviewRow session={s} now={now} onOpen={onOpen} />
          </li>
        ))}
      </ul>
    </div>
  )
}

/** O que fazer quando há sandboxes, mas nenhuma sessão que a pessoa possa abrir. */
function noSessionHint(sandboxes: SandboxView[], creates: boolean): string {
  if (sandboxes.some(canOpenSessions)) return "Crie uma sessão pelo + ao lado de uma sandbox na barra lateral."
  if (sandboxes.some((s) => allows(s, "sandbox:open"))) return "Suas sandboxes estão paradas: retome uma no menu dela."
  const others = "As sandboxes da lista são de outras pessoas, e só o dono abre as sessões."
  return creates ? `${others} Crie a sua em Nova sandbox.` : others
}

function Summary({ sessions }: { sessions: SessionView[] }) {
  const active = sessions.filter((s) => s.status === "active").length
  const unseen = sessions.filter((s) => s.unseen).length
  const waiting = sessions.filter((s) => s.alert?.waiting).length
  const parts = [
    `${sessions.length} ${sessions.length === 1 ? "sessão" : "sessões"}`,
    `${active} ${active === 1 ? "ativa" : "ativas"}`,
  ]
  if (waiting > 0) {
    parts.unshift(waiting === 1 ? "1 espera você" : `${waiting} esperam você`)
  }
  if (unseen > 0) {
    parts.push(`${unseen} com saída nova`)
  }
  return <p className="px-4 py-2 text-xs text-muted-foreground">{parts.join(" · ")}</p>
}

function OverviewRow({ session, now, onOpen }: { session: SessionView; now: Date; onOpen: (s: SessionView) => void }) {
  return (
    <button
      type="button"
      onClick={() => onOpen(session)}
      className="grid w-full grid-cols-[auto_1fr_auto] items-center gap-x-2.5 gap-y-1 px-4 py-2.5 text-left transition-colors duration-150 hover:bg-accent focus-visible:bg-accent focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-ring"
    >
      {session.alert ? <AlertIcon kind={session.alert.kind} /> : <StatusIcon status={session.status} />}
      <span className="flex min-w-0 items-baseline gap-2">
        <span className="truncate font-mono text-sm font-medium">{session.label}</span>
        <span className="truncate text-xs text-muted-foreground" title={session.sandboxId}>
          {session.sandboxLabel}
        </span>
        {session.background && <span className="shrink-0 text-xs text-muted-foreground">em segundo plano</span>}
        {session.mode === "autonomous" && <span className="shrink-0 text-xs text-muted-foreground">autônoma</span>}
        {session.recording && <RecordingMark />}
        {session.unseen && !session.alert && <Badge className="h-4 px-1.5 text-[0.6875rem]">saída nova</Badge>}
      </span>
      <span className="text-xs whitespace-nowrap text-muted-foreground">
        {session.alert ? (
          <>
            <span className="font-medium text-foreground">{ALERT_LABEL[session.alert.kind]}</span>
            {session.alert.at && ` · ${formatRelative(session.alert.at, now)}`}
          </>
        ) : (
          `${STATUS_LABEL[session.status]} · ${formatRelative(session.lastActivity, now)}`
        )}
      </span>
      {session.alert?.text && (
        <span className="col-start-2 col-end-4 line-clamp-2 text-sm break-words">{session.alert.text}</span>
      )}
      {session.preview.length > 0 && (
        <span className="col-start-2 col-end-4 flex min-w-0 flex-col font-mono text-xs leading-5 text-muted-foreground">
          {session.preview.slice(-3).map((line, i) => (
            <span key={i} className="truncate">
              {line}
            </span>
          ))}
        </span>
      )}
    </button>
  )
}

function OverviewSkeleton() {
  return (
    <div className="flex flex-col gap-4 p-4" aria-busy="true" aria-label="Carregando sessões">
      {Array.from({ length: 4 }, (_, i) => (
        <div key={i} className="flex flex-col gap-2">
          <Skeleton className="h-4 w-48" />
          <Skeleton className="h-3 w-96 max-w-full" />
        </div>
      ))}
    </div>
  )
}

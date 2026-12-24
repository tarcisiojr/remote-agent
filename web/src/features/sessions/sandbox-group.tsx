import { useEffect, useRef } from "react"
import {
  ChevronRightIcon,
  GitCommitVerticalIcon,
  MoreHorizontalIcon,
  PinIcon,
  PlusIcon,
  TimerIcon,
  UserRoundIcon,
  XIcon,
} from "lucide-react"

import { Collapsible, CollapsibleContent, CollapsibleTrigger } from "@/components/ui/collapsible"
import {
  SidebarGroup,
  SidebarGroupAction,
  SidebarGroupContent,
  SidebarGroupLabel,
  SidebarMenu,
  SidebarMenuAction,
  SidebarMenuButton,
  SidebarMenuItem,
} from "@/components/ui/sidebar"
import { Spinner } from "@/components/ui/spinner"
import { AlertIcon } from "@/features/alerts/alert-icon"
import { BlockedHostsNotice } from "@/features/network/blocked-hosts"
import { LossNotice } from "@/features/sandboxes/loss-notice"
import { SandboxMenu } from "@/features/sandboxes/sandbox-menu"
import { lifecycleText } from "@/lib/lifecycle"
import { allows } from "@/lib/permissions"
import { sandboxStatusText } from "@/lib/sandbox-state"
import { formatRelative } from "@/lib/session-status"
import { cn } from "@/lib/utils"
import { useEndingSessions } from "./ending"
import { Highlight, ReasonText } from "./highlight"
import { canOpenSessions, type SessionView } from "./model"
import { NewSessionPopover } from "./new-session-popover"
import type { Reason, SandboxMatch } from "./search"
import { RecordingMark, SandboxStateIcon, StatusIcon, UnseenMark } from "./status-icon"

/** Uma sandbox da barra lateral, com as sessões que a busca deixou. */
export function SandboxGroup({
  match,
  words,
  now,
  selectedKey,
  onSelect,
  onCreated,
  onEnd,
  open,
  onOpenChange,
  revealed,
  onRevealed,
}: {
  match: SandboxMatch
  words: string[]
  now: Date
  selectedKey: string | null
  onSelect: (session: SessionView) => void
  onCreated: (sandboxId: string, name: string) => void
  /** Pede para encerrar a sessão; quem recebe confirma com a pessoa. */
  onEnd: (session: SessionView) => void
  open: boolean
  onOpenChange: (open: boolean) => void
  revealed: boolean
  onRevealed?: () => void
}) {
  const { sandbox, sessions, reason, sessionReasons } = match
  const opens = allows(sandbox, "sandbox:open")
  const owner = sandbox.ownerName || "outra pessoa"
  const status = sandboxStatusText(sandbox.state, sandbox.connected, sandbox.loss)
  const accepts = canOpenSessions(sandbox)
  const next = lifecycleText(sandbox.lifecycle, now)
  const NextIcon = sandbox.lifecycle?.hold ? GitCommitVerticalIcon : TimerIcon
  const ending = useEndingSessions()
  const headerRef = useRef<HTMLButtonElement>(null)
  useEffect(() => {
    if (revealed) {
      headerRef.current?.focus()
      headerRef.current?.scrollIntoView?.({ block: "nearest" })
      onRevealed?.()
    }
  }, [revealed, onRevealed])
  return (
    <Collapsible open={open} onOpenChange={onOpenChange} className="group/collapsible">
      <SidebarGroup className="py-1">
        <SidebarGroupLabel
          render={<CollapsibleTrigger ref={headerRef} data-search-row />}
          className="gap-1.5 pr-14 text-xs text-sidebar-foreground pointer-coarse:h-11 pointer-coarse:pr-24"
          title={`${sandbox.label} (${sandbox.id})${opens ? "" : `, de ${owner}`}`}
        >
          <ChevronRightIcon className="transition-transform duration-150 group-data-[open]/collapsible:rotate-90" />
          <span className={cn("truncate", sandbox.label === sandbox.id && "font-mono")}>
            <Highlight text={sandbox.label} words={words} />
          </span>
          {status ? (
            <span className="flex shrink-0 items-center gap-1 font-sans text-muted-foreground">
              <SandboxStateIcon sandbox={sandbox} />
              {status}
            </span>
          ) : !opens ? (
            <span className="ml-1 shrink-0 text-muted-foreground">
              <UserRoundIcon aria-hidden className="size-3.5" />
              <span className="sr-only">de {owner}</span>
            </span>
          ) : (
            <span className="ml-1 shrink-0 font-sans text-muted-foreground">
              {sessions.length < sandbox.sessions.length && `${sessions.length} de `}
              {sandbox.sessions.length}
            </span>
          )}
          {sandbox.pinned && (
            <span className="shrink-0 text-muted-foreground" title="Fixada: a limpeza não a apaga">
              <PinIcon aria-hidden className="size-3" />
              <span className="sr-only">fixada</span>
            </span>
          )}
        </SidebarGroupLabel>
        <SandboxMenu
          sandbox={sandbox}
          trigger={
            <SidebarGroupAction
              aria-label={`Ações de ${sandbox.label}`}
              title="Ações da sandbox"
              className="top-2.5 right-9 pointer-coarse:top-4 pointer-coarse:right-14 pointer-coarse:after:-inset-3 pointer-coarse:after:block!"
            >
              <MoreHorizontalIcon />
            </SidebarGroupAction>
          }
        />
        {accepts && (
          <NewSessionPopover
            sandboxId={sandbox.id}
            teamId={sandbox.teamId}
            first={sandbox.sessions.length === 0}
            onCreated={onCreated}
            trigger={
              <SidebarGroupAction
                aria-label={`Nova sessão em ${sandbox.label}`}
                title="Nova sessão"
                className="top-2.5 pointer-coarse:top-4 pointer-coarse:after:-inset-3 pointer-coarse:after:block!"
              >
                <PlusIcon />
              </SidebarGroupAction>
            }
          />
        )}
        {next?.short && (
          <p title={next.full} className="flex items-center gap-1 pr-2 pb-1 pl-7.5 text-xs text-muted-foreground">
            <NextIcon aria-hidden className="size-3 shrink-0" />
            {next.short}
          </p>
        )}
        {reason && (
          <div className="pr-2 pb-1 pl-7.5">
            <ReasonText reason={reason} words={words} lead={6} />
          </div>
        )}
        <CollapsibleContent>
          <SidebarGroupContent>
            <SidebarMenu>
              {sandbox.loss && <LossNotice sandbox={sandbox} header={headerRef} />}
              {(sandbox.state === "running" || sandbox.state === "suspended") && sandbox.lastError && (
                <p className="px-2 py-1 text-xs text-pretty break-words text-muted-foreground">{sandbox.lastError}</p>
              )}
              {sandbox.state === "failed" && !sandbox.loss && sandbox.lastError && (
                <p className="px-2 py-1 text-xs break-words text-destructive">{sandbox.lastError}</p>
              )}
              {accepts && allows(sandbox, "sandbox:network") && <BlockedHostsNotice sandbox={sandbox} />}
              {!opens && (
                <p className="px-2 py-1 text-xs text-pretty text-muted-foreground">
                  Só {owner} abre as sessões desta sandbox.
                </p>
              )}
              {accepts && sandbox.sessions.length === 0 && (
                <p className="px-2 py-1 text-xs text-muted-foreground">Nenhuma sessão. Use + para criar.</p>
              )}
              {sessions.map((s) => (
                <SessionRow
                  key={s.key}
                  session={s}
                  reason={sessionReasons[s.key]}
                  words={words}
                  now={now}
                  selected={s.key === selectedKey}
                  onSelect={onSelect}
                  ending={ending.includes(s.key)}
                  onEnd={accepts ? onEnd : undefined}
                />
              ))}
            </SidebarMenu>
          </SidebarGroupContent>
        </CollapsibleContent>
      </SidebarGroup>
    </Collapsible>
  )
}

function SessionRow({
  session: s,
  reason,
  words,
  now,
  selected,
  onSelect,
  ending,
  onEnd,
}: {
  session: SessionView
  reason?: Reason
  words: string[]
  now: Date
  selected: boolean
  onSelect: (session: SessionView) => void
  ending: boolean
  /** Ausente quando a sandbox não aceita o pedido. */
  onEnd?: (session: SessionView) => void
}) {
  return (
    <SidebarMenuItem data-session-key={s.key}>
      <SidebarMenuButton
        data-search-row
        isActive={selected}
        aria-disabled={ending}
        onClick={() => !ending && onSelect(s)}
        className={cn(
          // A ação cabe no lugar do horário; só no toque, em que ela não some, precisa de espaço próprio.
          "group-hover/menu-item:bg-sidebar-accent group-has-data-[sidebar=menu-action]/menu-item:pr-2 pointer-coarse:h-11 pointer-coarse:group-has-data-[sidebar=menu-action]/menu-item:pr-12",
          reason && "h-auto flex-wrap gap-y-0 pointer-coarse:h-auto pointer-coarse:min-h-11"
        )}
      >
        {s.alert ? <AlertIcon kind={s.alert.kind} /> : <StatusIcon status={s.status} />}
        <span
          className="min-w-0 flex-1 truncate font-mono"
          title={s.background ? `${s.label} (em segundo plano)` : s.label}
        >
          <Highlight text={s.label} words={words} />
        </span>
        <span className="ml-auto flex shrink-0 items-center gap-1.5 text-xs text-muted-foreground">
          {s.recording && <RecordingMark />}
          {s.unseen && !s.alert && <UnseenMark />}
          <span
            className={cn(
              onEnd &&
                "transition-opacity duration-150 group-focus-within/menu-item:opacity-0 group-hover/menu-item:opacity-0 pointer-coarse:opacity-100!",
              onEnd && (selected || ending) && "opacity-0"
            )}
          >
            {formatRelative(s.alert?.at ?? s.lastActivity, now)}
          </span>
        </span>
        {reason && (
          <span className="w-full min-w-0 pl-5.5">
            <ReasonText reason={reason} words={words} lead={6} />
          </span>
        )}
      </SidebarMenuButton>
      {onEnd && (
        <SidebarMenuAction
          aria-label={`${ending ? "Encerrando" : "Encerrar"} ${s.label}`}
          title={ending ? "Encerrando" : "Encerrar sessão"}
          // Não usa `disabled`, que tiraria o foco do teclado daqui.
          aria-disabled={ending}
          onClick={() => !ending && onEnd(s)}
          className={cn(
            "opacity-0 transition-opacity duration-150 group-focus-within/menu-item:opacity-100 group-hover/menu-item:opacity-100 hover:bg-destructive/10 hover:text-destructive focus-visible:text-destructive pointer-coarse:top-0! pointer-coarse:right-0 pointer-coarse:w-11 pointer-coarse:text-muted-foreground pointer-coarse:opacity-100 pointer-coarse:after:hidden",
            (selected || ending) && "opacity-100"
          )}
        >
          {ending ? <Spinner aria-hidden /> : <XIcon />}
        </SidebarMenuAction>
      )}
    </SidebarMenuItem>
  )
}

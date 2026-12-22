import { useEffect, useRef } from "react"
import { ChevronRightIcon, MoreHorizontalIcon, PlusIcon, UserRoundIcon } from "lucide-react"

import { Collapsible, CollapsibleContent, CollapsibleTrigger } from "@/components/ui/collapsible"
import {
  SidebarGroup,
  SidebarGroupAction,
  SidebarGroupContent,
  SidebarGroupLabel,
  SidebarMenu,
  SidebarMenuButton,
  SidebarMenuItem,
} from "@/components/ui/sidebar"
import { AlertIcon } from "@/features/alerts/alert-icon"
import { SandboxMenu } from "@/features/sandboxes/sandbox-menu"
import { allows } from "@/lib/permissions"
import { sandboxStatusText } from "@/lib/sandbox-state"
import { formatRelative } from "@/lib/session-status"
import { cn } from "@/lib/utils"
import { Highlight, ReasonText } from "./highlight"
import { canOpenSessions, type SessionView } from "./model"
import { NewSessionPopover } from "./new-session-popover"
import type { Reason, SandboxMatch } from "./search"
import { SandboxStateIcon, StatusIcon, UnseenMark } from "./status-icon"

/** Uma sandbox da barra lateral, com as sessões que a busca deixou. */
export function SandboxGroup({
  match,
  words,
  now,
  selectedKey,
  onSelect,
  onCreated,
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
  open: boolean
  onOpenChange: (open: boolean) => void
  revealed: boolean
  onRevealed?: () => void
}) {
  const { sandbox, sessions, reason, sessionReasons } = match
  const opens = allows(sandbox, "sandbox:open")
  const owner = sandbox.ownerName || "outra pessoa"
  const status = sandboxStatusText(sandbox.state, sandbox.connected)
  const accepts = canOpenSessions(sandbox)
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
        {reason && (
          <div className="pr-2 pb-1 pl-7.5">
            <ReasonText reason={reason} words={words} lead={6} />
          </div>
        )}
        <CollapsibleContent>
          <SidebarGroupContent>
            <SidebarMenu>
              {sandbox.state === "failed" && sandbox.lastError && (
                <p className="px-2 py-1 text-xs break-words text-destructive">{sandbox.lastError}</p>
              )}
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
}: {
  session: SessionView
  reason?: Reason
  words: string[]
  now: Date
  selected: boolean
  onSelect: (session: SessionView) => void
}) {
  return (
    <SidebarMenuItem>
      <SidebarMenuButton
        data-search-row
        isActive={selected}
        onClick={() => onSelect(s)}
        className={cn("pointer-coarse:h-11", reason && "h-auto flex-wrap gap-y-0 pointer-coarse:h-auto")}
      >
        {s.alert ? <AlertIcon kind={s.alert.kind} /> : <StatusIcon status={s.status} />}
        <span
          className="min-w-0 flex-1 truncate font-mono"
          title={s.background ? `${s.label} (em segundo plano)` : s.label}
        >
          <Highlight text={s.label} words={words} />
        </span>
        <span className="ml-auto flex shrink-0 items-center gap-1.5 text-xs text-muted-foreground">
          {s.unseen && !s.alert && <UnseenMark />}
          {formatRelative(s.alert?.at ?? s.lastActivity, now)}
        </span>
        {reason && (
          <span className="w-full min-w-0 pl-5.5">
            <ReasonText reason={reason} words={words} lead={6} />
          </span>
        )}
      </SidebarMenuButton>
    </SidebarMenuItem>
  )
}

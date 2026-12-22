import { memo, useCallback, useDeferredValue, useEffect, useRef, useState, type KeyboardEvent } from "react"
import { ChevronRightIcon, MoreHorizontalIcon, PlusIcon } from "lucide-react"

import { Button } from "@/components/ui/button"
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from "@/components/ui/collapsible"
import {
  SidebarContent,
  SidebarGroup,
  SidebarGroupAction,
  SidebarGroupContent,
  SidebarGroupLabel,
  SidebarMenu,
  SidebarMenuButton,
  SidebarMenuItem,
  SidebarMenuSkeleton,
} from "@/components/ui/sidebar"
import { AlertIcon } from "@/features/alerts/alert-icon"
import { useMe } from "@/features/auth/auth-gate"
import { SandboxMenu } from "@/features/sandboxes/sandbox-menu"
import { sandboxStatusText } from "@/lib/sandbox-state"
import { formatRelative } from "@/lib/session-status"
import { cn } from "@/lib/utils"
import { Highlight, ReasonText } from "./highlight"
import { canOpenSessions, type SandboxView, type SessionView } from "./model"
import { NewSessionPopover } from "./new-session-popover"
import {
  filterSandboxes,
  hasCriteria,
  NO_CRITERIA,
  resultSummary,
  searchWords,
  waitingCount,
  type Criteria,
  type Reason,
  type SandboxMatch,
} from "./search"
import { SearchField } from "./search-field"
import { SandboxStateIcon, StatusIcon, UnseenMark } from "./status-icon"

interface ListProps {
  sandboxes: SandboxView[]
  loading: boolean
  now: Date
  selectedKey: string | null
  onSelect: (session: SessionView) => void
  onCreated: (sandboxId: string, name: string) => void
  /** Sandbox a mostrar, com o foco nela. */
  reveal: string | null
  onRevealed?: () => void
}

/** Linhas por onde as setas passam: sandboxes e sessões. */
const ROW = "[data-search-row]"

/** Busca, filtros e a lista de sandboxes da barra lateral. */
export function SandboxList(props: ListProps) {
  const { sandboxes, loading, reveal, onSelect } = props
  const me = useMe()
  const [criteria, setCriteria] = useState(NO_CRITERIA)
  // A digitação não espera a lista: com muitas sandboxes, ela atualiza em seguida.
  const applied = useDeferredValue(criteria)
  const regionRef = useRef<HTMLDivElement>(null)
  const inputRef = useRef<HTMLInputElement>(null)
  const originRef = useRef<HTMLElement | null>(null)

  // Mostrar uma sandbox desfaz a busca, que poderia escondê-la.
  const [lastReveal, setLastReveal] = useState(reveal)
  if (reveal !== lastReveal) {
    setLastReveal(reveal)
    if (reveal) {
      setCriteria(NO_CRITERIA)
    }
  }

  // Estável, para o memo de Results valer enquanto a pessoa digita.
  const clear = useCallback(() => {
    setCriteria(NO_CRITERIA)
    inputRef.current?.focus()
  }, [])

  /** Abre a primeira sessão da busca; sem texto ou sem sessão, só entra na lista. */
  const openFirst = (rows: HTMLElement[]) => {
    // Pelo texto atual: logo depois de digitar, a lista na tela ainda é a anterior.
    const first = criteria.text.trim() && filterSandboxes(sandboxes, criteria).flatMap((m) => m.sessions)[0]
    if (first) {
      onSelect(first)
    } else {
      rows[0]?.focus()
    }
  }

  const onKeyDown = (event: KeyboardEvent<HTMLElement>) => {
    // Menus e diálogos abertos daqui também propagam teclas, mas estão fora da barra.
    const target = event.target as HTMLElement
    const inField = target === inputRef.current
    if (!regionRef.current?.contains(target) || !(inField || target.matches(ROW))) {
      return
    }
    const rows = [...regionRef.current.querySelectorAll<HTMLElement>(ROW)]
    switch (event.key) {
      case "ArrowDown":
      case "ArrowUp": {
        const index = rows.indexOf(target) + (event.key === "ArrowDown" ? 1 : -1)
        if (index >= 0) {
          rows[Math.min(index, rows.length - 1)]?.focus()
        } else if (!inField) {
          inputRef.current?.focus()
        }
        break
      }
      case "Enter":
        if (!inField || event.nativeEvent.isComposing) {
          return
        }
        openFirst(rows)
        break
      case "Escape":
        setCriteria((c) => ({ ...c, text: "" }))
        if (originRef.current?.isConnected) {
          originRef.current.focus()
        } else if (inField) {
          target.blur()
        } else {
          inputRef.current?.focus()
        }
        originRef.current = null
        break
      default:
        return
    }
    event.preventDefault()
  }

  return (
    <div ref={regionRef} className="flex min-h-0 flex-1 flex-col" onKeyDown={onKeyDown}>
      {sandboxes.length > 0 && (
        <SearchField
          inputRef={inputRef}
          criteria={criteria}
          onChange={setCriteria}
          waiting={waitingCount(sandboxes)}
          mine={sandboxes.some((s) => s.ownerId && s.ownerId !== me.id) ? me.id : null}
          onFocus={(event) => {
            const from = event.relatedTarget
            if (from instanceof HTMLElement && !regionRef.current?.contains(from)) {
              originRef.current = from
            }
          }}
        />
      )}
      <SidebarContent>
        {loading && <SidebarSkeleton />}
        {!loading && sandboxes.length === 0 && (
          <p className="px-4 py-2 text-xs text-muted-foreground">Nenhuma sandbox ainda. Crie a primeira acima.</p>
        )}
        <Results {...props} criteria={applied} onClear={clear} />
      </SidebarContent>
    </div>
  )
}

const Results = memo(function Results({
  sandboxes,
  criteria,
  onClear,
  now,
  selectedKey,
  onSelect,
  onCreated,
  reveal,
  onRevealed,
}: ListProps & { criteria: Criteria; onClear: () => void }) {
  // Grupos recolhidos. A busca começa com todos abertos, para mostrar o que achou.
  const [collapsed, setCollapsed] = useState<ReadonlySet<string>>(new Set())
  const matches = filterSandboxes(sandboxes, criteria)
  const words = searchWords(criteria.text)
  const filtering = hasCriteria(criteria)
  return (
    <>
      <div className={cn("flex min-h-7 items-center justify-between gap-2 px-4", !filtering && "sr-only")}>
        <p role="status" className="text-xs text-muted-foreground">
          {filtering && resultSummary(matches)}
        </p>
        {filtering && (
          <Button variant="ghost" size="xs" className="-mr-2 pointer-coarse:h-11" onClick={onClear}>
            Limpar
          </Button>
        )}
      </div>
      {filtering && matches.length === 0 && (
        <p className="px-4 py-1 text-xs text-pretty text-muted-foreground">
          {words.length > 0
            ? "A busca olha título, repositório, branch, id, dono, sessão e a última saída. Tente menos palavras ou limpe os filtros."
            : "Nenhuma sandbox nesta situação agora."}
        </p>
      )}
      {matches.map((match) => {
        const { id } = match.sandbox
        const groupKey = filtering ? `busca:${id}` : id
        return (
          <SandboxGroup
            key={id}
            match={match}
            words={words}
            now={now}
            selectedKey={selectedKey}
            onSelect={onSelect}
            onCreated={onCreated}
            open={!collapsed.has(groupKey)}
            onOpenChange={(open) =>
              setCollapsed((prev) => {
                const next = new Set(prev)
                if (open) {
                  next.delete(groupKey)
                } else {
                  next.add(groupKey)
                }
                return next
              })
            }
            revealed={reveal === id}
            onRevealed={onRevealed}
          />
        )
      })}
    </>
  )
})

function SandboxGroup({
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
  const me = useMe()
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
          title={`${sandbox.label} (${sandbox.id})`}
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
          ) : (
            <span className="ml-1 shrink-0 font-sans text-muted-foreground">
              {sessions.length < sandbox.sessions.length && `${sessions.length} de `}
              {sandbox.sessions.length}
            </span>
          )}
        </SidebarGroupLabel>
        <SandboxMenu
          sandbox={sandbox}
          mine={!sandbox.ownerId || sandbox.ownerId === me.id}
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

function SidebarSkeleton() {
  return (
    <SidebarGroup>
      <SidebarMenu>
        {Array.from({ length: 4 }, (_, i) => (
          <SidebarMenuItem key={i}>
            <SidebarMenuSkeleton showIcon />
          </SidebarMenuItem>
        ))}
      </SidebarMenu>
    </SidebarGroup>
  )
}

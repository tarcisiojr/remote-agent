import { memo, useCallback, useDeferredValue, useRef, useState, type KeyboardEvent } from "react"

import { Button } from "@/components/ui/button"
import {
  SidebarContent,
  SidebarGroup,
  SidebarMenu,
  SidebarMenuItem,
  SidebarMenuSkeleton,
} from "@/components/ui/sidebar"
import { useMe } from "@/features/auth/auth-gate"
import { allows } from "@/lib/permissions"
import { cn } from "@/lib/utils"
import { EndSessionDialog } from "./end-session-dialog"
import type { SandboxView, SessionView } from "./model"
import { SandboxGroup } from "./sandbox-group"
import {
  filterSandboxes,
  hasCriteria,
  NO_CRITERIA,
  resultSummary,
  searchWords,
  waitingCount,
  type Criteria,
} from "./search"
import { SearchField } from "./search-field"

interface ListProps {
  sandboxes: SandboxView[]
  loading: boolean
  now: Date
  selectedKey: string | null
  onSelect: (session: SessionView) => void
  onCreated: (sandboxId: string, name: string) => void
  onEnded: (session: SessionView) => void
  /** Sandbox a mostrar, com o foco nela. */
  reveal: string | null
  onRevealed?: () => void
}

const NONE: ReadonlySet<string> = new Set()

/** Acrescenta ou tira `id` do conjunto, sem mudar o original. */
const toggled = (id: string, include: boolean) => (prev: ReadonlySet<string>) =>
  new Set(include ? [...prev, id] : [...prev].filter((other) => other !== id))

/** Linhas por onde as setas passam: sandboxes e sessões. */
const ROW = "[data-search-row]"

/** Busca, filtros e a lista de sandboxes da barra lateral. */
export function SandboxList(props: ListProps) {
  const { sandboxes, loading, reveal, onSelect, onEnded } = props
  const me = useMe()
  const [criteria, setCriteria] = useState(NO_CRITERIA)
  // A digitação não espera a lista: com muitas sandboxes, ela atualiza em seguida.
  const applied = useDeferredValue(criteria)
  // Aqui, e não na linha, para a confirmação não sumir se a busca esconder a sessão.
  const [asked, setAsked] = useState<SessionView | null>(null)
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
    // Enquanto um acento ou ideograma é composto, as teclas são do teclado.
    if (event.nativeEvent.isComposing) {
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
        if (!inField) {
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
          <p className="px-4 py-2 text-xs text-muted-foreground">
            {allows(me, "agents:use") ? "Nenhuma sandbox ainda. Crie a primeira acima." : "Nenhuma sandbox para ver."}
          </p>
        )}
        <Results {...props} criteria={applied} onClear={clear} onEnd={setAsked} />
      </SidebarContent>
      <EndSessionDialog session={asked} onClose={() => setAsked(null)} onEnded={onEnded} />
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
  onEnd,
  reveal,
  onRevealed,
}: Omit<ListProps, "onEnded"> & { criteria: Criteria; onClear: () => void; onEnd: (session: SessionView) => void }) {
  // Grupos recolhidos, fora e dentro da busca. Cada busca começa com todos
  // abertos, para mostrar o que achou, e não mexe nos de fora.
  const [collapsed, setCollapsed] = useState(NONE)
  const [collapsedInSearch, setCollapsedInSearch] = useState(NONE)
  const [lastCriteria, setLastCriteria] = useState(criteria)
  if (criteria !== lastCriteria) {
    setLastCriteria(criteria)
    setCollapsedInSearch(NONE)
  }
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
        return (
          <SandboxGroup
            key={id}
            match={match}
            words={words}
            now={now}
            selectedKey={selectedKey}
            onSelect={onSelect}
            onCreated={onCreated}
            onEnd={onEnd}
            open={!(filtering ? collapsedInSearch : collapsed).has(id)}
            onOpenChange={(open) => (filtering ? setCollapsedInSearch : setCollapsed)(toggled(id, !open))}
            revealed={reveal === id}
            onRevealed={onRevealed}
          />
        )
      })}
    </>
  )
})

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

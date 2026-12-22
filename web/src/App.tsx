import { lazy, Suspense, useCallback, useEffect, useRef, useState } from "react"
import { LayoutListIcon, PaperclipIcon } from "lucide-react"

import { Button } from "@/components/ui/button"
import { SidebarInset, SidebarProvider, SidebarTrigger } from "@/components/ui/sidebar"
import { Skeleton } from "@/components/ui/skeleton"
import { ToggleGroup, ToggleGroupItem } from "@/components/ui/toggle-group"
import { Tooltip, TooltipContent, TooltipTrigger } from "@/components/ui/tooltip"
import { AlertsPopover } from "@/features/alerts/alerts-popover"
import { useAlertNotices, useBrowserNotices } from "@/features/alerts/use-alert-notices"
import { AppSidebar } from "@/features/sessions/app-sidebar"
import { useVisibleHeight } from "@/hooks/use-touch"
import { GoToPalette } from "@/features/sessions/go-to-palette"
import { useSessionViews } from "@/features/sessions/hooks"
import { useSessionLink } from "@/features/sessions/use-session-link"
import { useOpenBackground } from "@/features/sessions/use-open-background"
import {
  alertedSessions,
  canOpenSessions,
  navigationOrder,
  neighborSession,
  type SessionView,
} from "@/features/sessions/model"
import { Overview } from "@/features/sessions/overview"
import { ChangesSheet } from "@/features/changes/changes-sheet"
import { SessionTitle } from "@/features/sessions/session-title"
import { ShortcutsPopover } from "@/features/shortcuts/shortcuts-popover"
import { EndSessionButton } from "@/features/terminal/end-session-button"
import type { FocusHandle } from "@/features/terminal/focus-view"
import { MergeRequestPopover } from "@/features/terminal/merge-request-popover"
import type { SettingsSectionId } from "@/features/settings/sections"
import { SettingsPage } from "@/features/settings/settings-page"
import { useProposals } from "@/features/settings/use-proposals"
import { isDemo, MAX_UPLOAD_BYTES } from "@/lib/api"
import { formatBytes } from "@/lib/attachments"
import { sessionKey } from "@/lib/session-status"
import { matchShortcut, type ShortcutAction } from "@/lib/shortcuts"
import { createDemoTransport, createWebSocketTransport } from "@/lib/terminal-transport"

// O terminal (xterm) é o maior pedaço do bundle: só carrega ao abrir uma sessão.
const FocusView = lazy(() => import("@/features/terminal/focus-view"))

type Mode = "overview" | "focus" | "settings"
interface Selection {
  sandboxId: string
  name: string
}

const transportFactory = isDemo ? createDemoTransport : createWebSocketTransport

export function App() {
  useVisibleHeight()
  const { query, sandboxes, now, markSeen } = useSessionViews()
  const [mode, setMode] = useState<Mode>("overview")
  const [settingsSection, setSettingsSection] = useState<SettingsSectionId>("connections")
  // Nome pedido pelo agente, para o formulário de variáveis já abrir com ele.
  const [secretDraft, setSecretDraft] = useState("")
  const [selection, setSelection] = useState<Selection | null>(null)
  const focusRef = useRef<FocusHandle>(null)
  const [goTo, setGoTo] = useState(false)
  // Onde estava o foco ao abrir a paleta, para quando o destino não abre.
  const goToOrigin = useRef<Element | null>(null)
  // Sandbox a mostrar na barra lateral, escolhida na paleta.
  const [reveal, setReveal] = useState<string | null>(null)

  const selectedKey = selection ? sessionKey(selection.sandboxId, selection.name) : null
  const order = navigationOrder(sandboxes)
  const selected = order.find((s) => s.key === selectedKey) ?? null
  const selectedSandbox = selected && sandboxes.find((s) => s.id === selected.sandboxId)
  const focused = mode === "focus" && selection !== null

  // Enquanto a sessão está em foco, a saída dela conta como vista.
  const selectedActivity = selected && Math.max(selected.lastActivity.getTime(), selected.alert?.at.getTime() ?? 0)
  useEffect(() => {
    if (mode === "focus" && selectedKey && selectedActivity !== null) {
      markSeen(selectedKey, new Date(Math.max(Date.now(), selectedActivity)))
    }
  }, [mode, selectedKey, selectedActivity, markSeen])

  const openBackground = useOpenBackground()
  const open = useCallback(
    async (s: Pick<SessionView, "sandboxId" | "name"> & { background?: boolean }) => {
      // Um agente em segundo plano só tem terminal depois de ligado a uma sessão.
      if (s.background && !(await openBackground(s.sandboxId, s.name))) {
        return false
      }
      setSelection({ sandboxId: s.sandboxId, name: s.name })
      setMode("focus")
      return true
    },
    [openBackground]
  )

  useSessionLink({
    ready: query.isSuccess,
    sandboxes,
    focused: focused ? selection : null,
    onOpen: (s) => void open(s),
  })

  const notices = useBrowserNotices()
  useAlertNotices(order, {
    ready: query.isSuccess,
    focusedKey: focused ? selectedKey : null,
    browser: notices.enabled,
    onOpen: (s) => void open(s),
  })

  // Uma proposta do agente esperando aprovação leva direto a ela.
  const proposals = useProposals().data?.length ?? 0
  const openSettings = () => {
    setSecretDraft("")
    if (proposals > 0) {
      setSettingsSection("blueprints")
    }
    setMode("settings")
  }

  const openSecret = (name: string) => {
    setSecretDraft(name)
    setSettingsSection("secrets")
    setMode("settings")
  }

  // Quando o pedido termina, a sessão em foco pode já ser outra.
  const latestKey = useRef(selectedKey)
  useEffect(() => {
    latestKey.current = selectedKey
  })
  const sessionEnded = useCallback((s: SessionView) => {
    if (s.key === latestKey.current) {
      setSelection(null)
      setMode((current) => (current === "focus" ? "overview" : current))
    }
  }, [])

  const goToSession = async (s: SessionView) => {
    if (!(await open(s))) {
      if (goToOrigin.current instanceof HTMLElement) {
        goToOrigin.current.focus()
      }
    } else if (focused && s.key === selectedKey) {
      // A sessão que já está na tela não monta outro terminal, que pegaria o foco.
      focusRef.current?.focusTerminal()
    }
  }

  const clearReveal = useCallback(() => setReveal(null), [])

  useShortcuts((action) => {
    // Com a paleta aberta, os outros atalhos mudariam a tela por trás dela.
    if (goTo && action !== "go-to") {
      return
    }
    switch (action) {
      case "go-to":
        if (!goTo) {
          goToOrigin.current = document.activeElement
        }
        setGoTo(!goTo)
        break
      case "next-session":
      case "previous-session": {
        const next = neighborSession(order, selectedKey, action === "next-session" ? 1 : -1)
        if (next) {
          void open(next)
        }
        break
      }
      case "next-alert": {
        const next = neighborSession(alertedSessions(order), selectedKey, 1)
        if (next) {
          void open(next)
        }
        break
      }
      case "overview":
        setMode("overview")
        break
      case "focus":
        if (selection) {
          setMode("focus")
          focusRef.current?.focusTerminal()
        }
        break
      case "attach":
        focusRef.current?.attach()
        break
    }
  })

  return (
    <SidebarProvider className="h-(--app-height,100svh) min-h-0">
      <AppSidebar
        sandboxes={sandboxes}
        loading={query.isPending}
        now={now}
        selectedKey={focused ? selectedKey : null}
        onSelect={(s) => void open(s)}
        onCreated={(sandboxId, name) => void open({ sandboxId, name })}
        onEnded={sessionEnded}
        onOpenSettings={openSettings}
        settingsActive={mode === "settings"}
        reveal={reveal}
        onRevealed={clearReveal}
      />
      <GoToPalette
        open={goTo}
        onOpenChange={setGoTo}
        sandboxes={sandboxes}
        onOpenSession={(s) => void goToSession(s)}
        onShowSandbox={(s) => setReveal(s.id)}
      />
      <SidebarInset className="flex h-full min-w-0 flex-col">
        <header className="flex h-11 shrink-0 items-center gap-2 border-b border-border px-3 pointer-coarse:h-14">
          <SidebarTrigger aria-label="Mostrar ou esconder a barra lateral" className="pointer-coarse:size-11" />
          {focused ? (
            <SessionTitle key={selectedKey} session={selected} requested={selection} now={now} />
          ) : (
            <h1 className="truncate text-sm font-semibold">{mode === "settings" ? "Configurações" : "Visão geral"}</h1>
          )}

          <div className="ml-auto flex shrink-0 items-center gap-1">
            {focused && selected && (
              <>
                <AttachButton onAttach={() => focusRef.current?.attach()} />
                <ChangesSheet sandboxId={selected.sandboxId} now={now} />
                {/* O MR ou PR só faz sentido com repositório. */}
                {selectedSandbox?.repoUrl && (
                  <MergeRequestPopover sandboxId={selected.sandboxId} repoUrl={selectedSandbox.repoUrl} />
                )}
                {selectedSandbox && canOpenSessions(selectedSandbox) && (
                  <EndSessionButton session={selected} onEnded={sessionEnded} />
                )}
              </>
            )}
            <AlertsPopover
              sessions={order}
              now={now}
              onOpen={(s) => void open(s)}
              onSecret={openSecret}
              notices={notices}
            />
            {mode !== "overview" && (
              <Button
                variant="ghost"
                size="icon-sm"
                aria-label="Voltar à visão geral"
                className="md:hidden pointer-coarse:size-11"
                onClick={() => setMode("overview")}
              >
                <LayoutListIcon />
              </Button>
            )}
            <ToggleGroup
              className="ml-1 hidden md:flex"
              size="sm"
              variant="outline"
              value={[mode]}
              onValueChange={(value: string[]) => {
                if (value[0] === "overview" || (value[0] === "focus" && selection)) {
                  setMode(value[0])
                }
              }}
              aria-label="Modo de exibição"
            >
              <ToggleGroupItem value="overview" className="pointer-coarse:h-11">
                Visão geral
              </ToggleGroupItem>
              <ToggleGroupItem value="focus" disabled={!selection} className="pointer-coarse:h-11">
                Foco
              </ToggleGroupItem>
            </ToggleGroup>
            <span className="hidden md:contents">
              <ShortcutsPopover />
            </span>
          </div>
        </header>

        <div className="flex min-h-0 flex-1 flex-col overflow-auto">
          {mode === "settings" ? (
            <SettingsPage
              section={settingsSection}
              secretName={secretDraft}
              onSectionChange={(section) => {
                setSecretDraft("")
                setSettingsSection(section)
              }}
              onOpenSession={(sandboxId, name) => void open({ sandboxId, name })}
              onShowSandbox={setReveal}
            />
          ) : focused ? (
            <Suspense fallback={<TerminalSkeleton />}>
              <FocusView ref={focusRef} session={selected} requested={selection} transportFactory={transportFactory} />
            </Suspense>
          ) : (
            <Overview
              sandboxes={sandboxes}
              loading={query.isPending}
              error={query.error}
              now={now}
              onOpen={(s) => void open(s)}
              onRetry={() => void query.refetch()}
            />
          )}
        </div>
      </SidebarInset>
    </SidebarProvider>
  )
}

/** Identificação da sessão em foco, no cabeçalho único. */
function AttachButton({ onAttach }: { onAttach: () => void }) {
  return (
    <Tooltip>
      <TooltipTrigger
        render={
          <Button variant="ghost" size="sm" onClick={onAttach} className="pointer-coarse:hidden">
            <PaperclipIcon data-icon="inline-start" />
            Anexar
          </Button>
        }
      />
      <TooltipContent>
        Envia para a sandbox e digita o caminho no terminal. Também dá para colar ou arrastar. Até{" "}
        {formatBytes(MAX_UPLOAD_BYTES)}.
      </TooltipContent>
    </Tooltip>
  )
}

function TerminalSkeleton() {
  return (
    <div className="flex flex-1 flex-col gap-2 bg-terminal p-4" aria-busy="true" aria-label="Carregando o terminal">
      <Skeleton className="h-3 w-64" />
      <Skeleton className="h-3 w-96 max-w-full" />
      <Skeleton className="h-3 w-48" />
    </div>
  )
}

/**
 * Escuta os atalhos na fase de captura, antes do terminal: assim Ctrl+Shift+…
 * funciona mesmo com o foco no xterm, e nenhuma outra tecla é interceptada.
 */
function useShortcuts(handler: (action: ShortcutAction) => void) {
  const handlerRef = useRef(handler)
  useEffect(() => {
    handlerRef.current = handler
  })
  useEffect(() => {
    const onKeyDown = (event: KeyboardEvent) => {
      const action = matchShortcut(event)
      if (action) {
        event.preventDefault()
        event.stopPropagation()
        // Segurar a tecla percorre sessões, mas não pode abrir e fechar a paleta sem parar.
        if (!(event.repeat && action === "go-to")) {
          handlerRef.current(action)
        }
      }
    }
    window.addEventListener("keydown", onKeyDown, { capture: true })
    return () => window.removeEventListener("keydown", onKeyDown, { capture: true })
  }, [])
}

export default App

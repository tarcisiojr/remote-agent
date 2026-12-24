import { lazy, Suspense, useCallback, useEffect, useRef, useState } from "react"

import { SidebarInset, SidebarProvider } from "@/components/ui/sidebar"
import { Skeleton } from "@/components/ui/skeleton"
import { useAlertNotices, useBrowserNotices } from "@/features/alerts/use-alert-notices"
import { AgentLoginNotice } from "@/features/settings/agent-login-notice"
import { AppHeader, type Mode } from "@/features/header/app-header"
import { AcceptDialog } from "@/features/handoff/accept-dialog"
import { AppSidebar } from "@/features/sessions/app-sidebar"
import { authorizationReturn } from "@/features/connections/authorization"
import { useVisibleHeight } from "@/hooks/use-touch"
import { GoToPalette } from "@/features/sessions/go-to-palette"
import { useSessionViews } from "@/features/sessions/hooks"
import { useSessionLink } from "@/features/sessions/use-session-link"
import { useOpenBackground } from "@/features/sessions/use-open-background"
import { alertedSessions, navigationOrder, neighborSession, type SessionView } from "@/features/sessions/model"
import { Overview } from "@/features/sessions/overview"
import type { FocusHandle } from "@/features/terminal/focus-view"
import { SplitsPage, type SplitPlace } from "@/features/splits/splits-page"
import type { SettingsSectionId } from "@/features/settings/sections"
import { SettingsPage } from "@/features/settings/settings-page"
import { useProposals } from "@/features/settings/use-proposals"
import { isDemo, type Connection } from "@/lib/api"
import { forgetSettings, noteSettings, rememberedSettings } from "@/lib/session-link"
import { sessionKey } from "@/lib/session-status"
import { matchShortcut, type ShortcutAction } from "@/lib/shortcuts"
import {
  createDemoTransport,
  createWebSocketTransport,
  driveByWebSocket,
  driveDemo,
  watchByWebSocket,
  watchDemo,
} from "@/lib/terminal-transport"

// O terminal (xterm) é o maior pedaço do bundle: só carrega ao abrir uma sessão.
const FocusView = lazy(() => import("@/features/terminal/focus-view"))

const WatchView = lazy(() => import("@/features/sharing/watch-view"))

interface Selection {
  sandboxId: string
  name: string
}

const transportFactory = isDemo ? createDemoTransport : createWebSocketTransport
const watchFactory = isDemo ? watchDemo : watchByWebSocket
const driveFactory = isDemo ? driveDemo : driveByWebSocket

export function App() {
  useVisibleHeight()
  const { query, sandboxes, now, markSeen } = useSessionViews()
  // De volta de uma autorização, o resultado está nas contas de código ou nos servidores
  // MCP. Quem estava nas configurações quando o login acabou volta a elas.
  const [returning] = useState(() => {
    if (authorizationReturn(window.location.search)) return "connections"
    return authorizationReturn(window.location.search, "mcp_login") ? "profiles" : rememberedSettings()
  })
  const [mode, setMode] = useState<Mode>(returning ? "settings" : "overview")
  const [settingsSection, setSettingsSection] = useState((returning ?? "connections") as SettingsSectionId)
  useEffect(() => forgetSettings(), [])
  useEffect(() => noteSettings(mode === "settings" ? settingsSection : null), [mode, settingsSection])
  // Nome pedido pelo agente, para o formulário de variáveis já abrir com ele.
  const [secretDraft, setSecretDraft] = useState("")
  const [selection, setSelection] = useState<Selection | null>(null)
  // Convite da sessão de outra pessoa que está na tela.
  const [watching, setWatching] = useState<string | null>(null)
  const watched = mode === "watch" ? watching : null
  // Trabalho que outra pessoa quer passar, aberto por cima da tela.
  const [receiving, setReceiving] = useState<string | null>(null)
  const [splitPlace, setSplitPlace] = useState<SplitPlace>({ at: "list" })
  const divided = mode === "splits" && splitPlace.at === "split" ? splitPlace.id : null
  const focusRef = useRef<FocusHandle>(null)
  const [goTo, setGoTo] = useState(false)
  // Onde estava o foco ao abrir a paleta, para quando o destino não abre.
  const goToOrigin = useRef<Element | null>(null)
  // Sandbox a mostrar na barra lateral, escolhida na paleta.
  const [reveal, setReveal] = useState<string | null>(null)

  const selectedKey = selection ? sessionKey(selection.sandboxId, selection.name) : null
  const order = navigationOrder(sandboxes)
  const selected = order.find((s) => s.key === selectedKey) ?? null
  const selectedSandbox = sandboxes.find((s) => s.id === selected?.sandboxId) ?? null
  const focused = mode === "focus" && selection !== null

  // Enquanto a sessão está em foco, a saída dela conta como vista.
  const selectedActivity = selected && Math.max(selected.lastActivity.getTime(), selected.alert?.at?.getTime() ?? 0)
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

  const watch = useCallback((shareId: string) => {
    setWatching(shareId)
    setMode("watch")
  }, [])

  const openSplits = useCallback((place: SplitPlace) => {
    setSplitPlace(place)
    setMode("splits")
  }, [])
  const openSplit = useCallback((id: string) => openSplits({ at: "split", id }), [openSplits])

  useSessionLink({
    ready: query.isSuccess,
    sandboxes,
    focused: receiving
      ? { handoffId: receiving }
      : watched
        ? { shareId: watched }
        : divided
          ? { splitId: divided }
          : focused
            ? selection
            : null,
    onOpen: (s) => void open(s),
    onWatch: watch,
    onReceive: setReceiving,
    onDivided: openSplit,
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

  const openAccounts = (stopped: Pick<Connection, "teamId">) => {
    setSecretDraft("")
    setSettingsSection(stopped.teamId ? "teams" : "connections")
    setMode("settings")
  }

  const openMcpLogins = () => {
    setSecretDraft("")
    setSettingsSection("profiles")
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
        onOpenSplits={() => openSplits({ at: "list" })}
        splitsActive={mode === "splits"}
        watching={watched}
        onWatch={watch}
        onReceive={setReceiving}
        reveal={reveal}
        onRevealed={clearReveal}
      />
      <AcceptDialog handoffId={receiving} onClose={() => setReceiving(null)} />
      <GoToPalette
        open={goTo}
        onOpenChange={setGoTo}
        sandboxes={sandboxes}
        onOpenSession={(s) => void goToSession(s)}
        onShowSandbox={(s) => setReveal(s.id)}
      />
      <SidebarInset className="flex h-full min-w-0 flex-col">
        <AppHeader
          mode={mode}
          onMode={setMode}
          selection={selection}
          session={selected}
          sandbox={selectedSandbox}
          sessions={order}
          now={now}
          notices={notices}
          onOpen={(s) => void open(s)}
          onSecret={openSecret}
          onAccounts={openAccounts}
          onMcpLogins={openMcpLogins}
          onEnded={sessionEnded}
          onAttach={() => focusRef.current?.attach()}
          onTerminal={() => focusRef.current?.focusTerminal()}
        />

        {!(mode === "settings" && settingsSection === "agent-logins") && (
          <AgentLoginNotice
            onAnswer={() => {
              setSecretDraft("")
              setSettingsSection("agent-logins")
              setMode("settings")
            }}
          />
        )}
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
          ) : mode === "splits" ? (
            <SplitsPage
              place={splitPlace}
              onPlace={setSplitPlace}
              now={now}
              onOpenSession={(sandboxId, name) => void open({ sandboxId, name })}
              onShowSandbox={setReveal}
            />
          ) : watched ? (
            <Suspense fallback={<TerminalSkeleton />}>
              <WatchView
                key={watched}
                shareId={watched}
                now={now}
                connect={watchFactory}
                drive={driveFactory}
                onLeave={() => setMode("overview")}
              />
            </Suspense>
          ) : focused ? (
            <Suspense fallback={<TerminalSkeleton />}>
              <FocusView
                now={now}
                ref={focusRef}
                session={selected}
                requested={selection}
                transportFactory={transportFactory}
              />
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

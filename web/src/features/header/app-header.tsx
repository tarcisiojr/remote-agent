import { useRef } from "react"
import { LayoutListIcon, PaperclipIcon } from "lucide-react"

import { BrandMark } from "@/components/brand"
import { Button } from "@/components/ui/button"
import { SidebarTrigger, useSidebar } from "@/components/ui/sidebar"
import { ToggleGroup, ToggleGroupItem } from "@/components/ui/toggle-group"
import { Tooltip, TooltipContent, TooltipTrigger } from "@/components/ui/tooltip"
import { AlertsPopover } from "@/features/alerts/alerts-popover"
import { EditorButton } from "@/features/editor/editor-button"
import { useOpenInEditor } from "@/features/editor/use-editors"
import type { useBrowserNotices } from "@/features/alerts/use-alert-notices"
import { useProductName } from "@/features/auth/use-product-name"
import { ChangesSheet } from "@/features/changes/changes-sheet"
import { useStoppedAccounts } from "@/features/connections/use-connections"
import { useStoppedMcpLogins } from "@/features/connections/use-mcp-logins"
import { RecordPopover } from "@/features/recordings/record-popover"
import { useSessionRecording } from "@/features/recordings/use-recordings"
import { canOpenSessions, type SandboxView, type SessionView } from "@/features/sessions/model"
import { SessionTitle } from "@/features/sessions/session-title"
import { SharePopover } from "@/features/sharing/share-popover"
import { SuggestionsPanel } from "@/features/sharing/suggestions-panel"
import { useSessionShares } from "@/features/sharing/use-sharing"
import { ShortcutsPopover } from "@/features/shortcuts/shortcuts-popover"
import { EndSessionButton } from "@/features/terminal/end-session-button"
import { MergeRequestPopover } from "@/features/terminal/merge-request-popover"
import { useIsTouch } from "@/hooks/use-touch"
import { MAX_UPLOAD_BYTES, type Connection } from "@/lib/api"
import { formatBytes } from "@/lib/attachments"
import { allows } from "@/lib/permissions"
import { LABELS_FIT, placeActions, PLAIN_FITS, useHeaderSpace, type HeaderAction } from "./header-space"
import { MoreMenu } from "./more-menu"
import type { PanelHandle } from "./use-panel"

export type Mode = "overview" | "focus" | "settings" | "watch" | "splits"

const TITLES: Record<Mode, string> = {
  overview: "Visão geral",
  focus: "Visão geral",
  settings: "Configurações",
  watch: "Sessão compartilhada",
  splits: "Tarefas divididas",
}

interface AppHeaderProps {
  mode: Mode
  onMode: (mode: "overview" | "focus") => void
  /** Sessão escolhida, mesmo que ainda não exista na lista. */
  selection: { sandboxId: string; name: string } | null
  session: SessionView | null
  sandbox: SandboxView | null
  /** Todas as sessões, para o sino e para o título não se confundir com outro. */
  sessions: SessionView[]
  now: Date
  notices: ReturnType<typeof useBrowserNotices>
  onOpen: (session: SessionView) => void
  onSecret: (name: string) => void
  /** Abre as contas de código, para conectar de novo a que parou. */
  onAccounts: (account: Connection) => void
  onMcpLogins: () => void
  onEnded: (session: SessionView) => void
  onAttach: () => void
  /** Devolve o foco ao terminal. */
  onTerminal: () => void
}

/**
 * Cabeçalho único da aplicação. No terminal, o título da sessão tem prioridade:
 * o que não cabe ao lado dele vai para o menu "…", e Encerrar fica sempre à vista.
 */
export function AppHeader(props: AppHeaderProps) {
  const { mode, onMode, selection, session, sandbox, sessions, now, onOpen } = props
  const header = useRef<HTMLElement>(null)
  const sidebar = useRef<HTMLButtonElement>(null)
  const menu = useRef<HTMLButtonElement>(null)
  const alerts = useRef<PanelHandle>(null)
  const changes = useRef<PanelHandle>(null)
  const mergeRequest = useRef<PanelHandle>(null)
  const share = useRef<PanelHandle>(null)
  const record = useRef<PanelHandle>(null)
  const editor = useRef<PanelHandle>(null)
  const shortcuts = useRef<PanelHandle>(null)
  const space = useHeaderSpace(header)
  const touch = useIsTouch()
  const { state, isMobile } = useSidebar()
  const productName = useProductName()

  const focused = mode === "focus" && selection !== null
  const accounts = useStoppedAccounts()
  const logins = useStoppedMcpLogins()
  const waiting = {
    sessions: sessions.filter((s) => s.alert?.waiting).length,
    accounts: accounts.length,
    logins: logins.length,
  }
  const repoUrl = sandbox?.repoUrl ?? ""
  const shareable = focused && session !== null && sandbox !== null && allows(sandbox, "sandbox:share")
  const sharing = useSessionShares(session?.sandboxId ?? "", session?.name ?? "", {
    enabled: shareable,
    waiting: session?.suggestions,
  }).data
  // Proibido e sem ninguém para tirar, o botão não serve para nada.
  const canShare = shareable && (!sharing || sharing.policy.watch.value || sharing.shares.length > 0)
  const watched = sharing?.shares.some((s) => s.watching) ?? false
  const recordable = focused && session !== null && sandbox !== null && allows(sandbox, "sandbox:record")
  const recording = useSessionRecording(session?.sandboxId ?? "", session?.name ?? "", {
    enabled: recordable,
    listed: session?.recording,
  }).data
  // Gravando, quem diz isso e para é a faixa acima do terminal.
  const canRecord = recordable && !!recording?.policy.enabled.value && !recording.current
  const editors = useOpenInEditor(focused ? sandbox : null)
  const available: HeaderAction[] = ["alerts", "overview", "shortcuts"]
  if (session) {
    available.push("changes")
    // No toque, anexar fica junto do campo de mensagem.
    if (!touch) {
      available.push("attach")
    }
    // O MR ou PR só faz sentido com repositório.
    if (repoUrl) {
      available.push("merge-request")
    }
    // Com alguém olhando, o botão não vai para o menu: quem é dono precisa ver.
    if (canShare && !watched) {
      available.push("share")
    }
    if (canRecord) {
      available.push("record")
    }
    // O mesmo, com um editor em uso.
    if (editors.usable && editors.connected === 0) {
      available.push("editor")
    }
  }
  const hidden = focused ? placeActions(space, available) : []
  const modes = space >= (focused ? LABELS_FIT : PLAIN_FITS)

  const leave = () => {
    // O botão usado some com o terminal; o foco fica no cabeçalho.
    sidebar.current?.focus()
    onMode("overview")
  }
  const run = (action: HeaderAction) => {
    switch (action) {
      case "alerts":
        return alerts.current?.open()
      case "changes":
        return changes.current?.open()
      case "merge-request":
        return mergeRequest.current?.open()
      case "share":
        return share.current?.open()
      case "record":
        return record.current?.open()
      case "editor":
        return editor.current?.open()
      case "shortcuts":
        return shortcuts.current?.open()
      case "attach":
        return props.onAttach()
      case "overview":
        return leave()
    }
  }

  return (
    <header
      ref={header}
      className="@container/header flex h-11 shrink-0 items-center border-b border-border pointer-coarse:h-14"
    >
      <div className="flex min-w-0 flex-1 items-center gap-1 px-1 @min-[30rem]/header:gap-2 @min-[30rem]/header:px-3">
        <SidebarTrigger
          ref={sidebar}
          aria-label="Mostrar ou esconder a barra lateral"
          className="shrink-0 pointer-coarse:size-11"
        />
        {/* A marca fica na lateral; com ela recolhida, vem para cá. No celular, o espaço é do título. */}
        {state === "collapsed" && !isMobile && <BrandMark label={productName} />}
        {focused ? (
          <SessionTitle
            key={`${selection.sandboxId}/${selection.name}`}
            session={session}
            requested={selection}
            others={sessions.filter((s) => s !== session).map((s) => s.label)}
            now={now}
          />
        ) : (
          <h1 className="truncate text-sm font-semibold">{TITLES[mode]}</h1>
        )}

        <div className="ml-auto flex shrink-0 items-center gap-1">
          {focused && session && (
            <>
              {available.includes("attach") && !hidden.includes("attach") && <AttachButton onAttach={props.onAttach} />}
              <ChangesSheet
                ref={changes}
                menu={hidden.includes("changes") ? menu : undefined}
                sandboxId={session.sandboxId}
                now={now}
              />
              {repoUrl && (
                <MergeRequestPopover
                  ref={mergeRequest}
                  menu={hidden.includes("merge-request") ? menu : undefined}
                  sandboxId={session.sandboxId}
                  repoUrl={repoUrl}
                />
              )}
              {sharing && (
                <SuggestionsPanel
                  key={`suggestions/${session.key}`}
                  session={session}
                  suggestions={sharing.suggestions}
                  now={now}
                  onTerminal={props.onTerminal}
                />
              )}
              {canShare && (
                <SharePopover
                  key={session.key}
                  ref={share}
                  menu={hidden.includes("share") ? menu : undefined}
                  sandboxId={session.sandboxId}
                  session={session.name}
                  teamIds={[sandbox?.teamId, sandbox?.originTeam].filter((id) => !!id) as string[]}
                  now={now}
                />
              )}
              {canRecord && (
                <RecordPopover
                  key={`record/${session.key}`}
                  ref={record}
                  menu={hidden.includes("record") ? menu : undefined}
                  sandboxId={session.sandboxId}
                  session={session.name}
                  state={recording}
                />
              )}
              {sandbox && (
                <EditorButton
                  key={`editor/${sandbox.id}`}
                  ref={editor}
                  menu={hidden.includes("editor") ? menu : undefined}
                  sandbox={sandbox}
                  usable={editors.usable}
                  connected={editors.connected}
                />
              )}
              {sandbox && canOpenSessions(sandbox) && <EndSessionButton session={session} onEnded={props.onEnded} />}
            </>
          )}
          <AlertsPopover
            ref={alerts}
            menu={hidden.includes("alerts") ? menu : undefined}
            sessions={sessions}
            accounts={accounts}
            logins={logins}
            waiting={waiting}
            now={now}
            onOpen={onOpen}
            onSecret={props.onSecret}
            onAccounts={props.onAccounts}
            onMcpLogins={props.onMcpLogins}
            notices={props.notices}
          />
          {mode !== "overview" && !modes && !hidden.includes("overview") && (
            <Button
              variant="ghost"
              size="icon-sm"
              aria-label="Voltar à visão geral"
              title="Voltar à visão geral"
              className="pointer-coarse:size-11"
              onClick={leave}
            >
              <LayoutListIcon />
            </Button>
          )}
          {modes && (
            <ToggleGroup
              className="ml-1"
              size="sm"
              variant="outline"
              value={[mode]}
              onValueChange={(value: string[]) => {
                if (value[0] === "overview" || (value[0] === "focus" && selection)) {
                  onMode(value[0])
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
          )}
          {(focused || modes) && (
            <ShortcutsPopover ref={shortcuts} menu={hidden.includes("shortcuts") ? menu : undefined} />
          )}
          {hidden.length > 0 && (
            <MoreMenu trigger={menu} actions={hidden} waiting={waiting} repoUrl={repoUrl} onAction={run} />
          )}
        </div>
      </div>
    </header>
  )
}

function AttachButton({ onAttach }: { onAttach: () => void }) {
  return (
    <Tooltip>
      <TooltipTrigger
        render={
          <Button variant="ghost" size="sm" onClick={onAttach}>
            <PaperclipIcon data-icon="inline-start" />
            <span className="sr-only @min-[60rem]/header:not-sr-only">Anexar</span>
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

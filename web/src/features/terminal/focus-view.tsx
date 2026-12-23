import { useImperativeHandle, useRef, useState, type DragEvent, type Ref } from "react"
import { TerminalSquareIcon } from "lucide-react"

import { Empty, EmptyDescription, EmptyHeader, EmptyMedia, EmptyTitle } from "@/components/ui/empty"
import { useIsTouch } from "@/hooks/use-touch"
import { filesFrom } from "@/lib/attachments"
import type { TransportFactory } from "@/lib/terminal-transport"
import { ControlStrip } from "@/features/sharing/control-strip"
import { LoginNotice } from "@/features/sharing/login-notice"
import type { SessionView } from "../sessions/model"
import { TerminalView, type TerminalHandle } from "./terminal-view"
import { TouchControls } from "./touch-controls"
import { useAttachments } from "./use-attachments"

/** Ações que o restante da aplicação pode disparar na visão de foco. */
export interface FocusHandle {
  attach(): void
  focusTerminal(): void
}

export interface FocusViewProps {
  session: SessionView | null
  /** Sessão pedida, mesmo que ela não exista mais. */
  requested: { sandboxId: string; name: string }
  transportFactory: TransportFactory
  now: Date
  ref?: Ref<FocusHandle>
}

/**
 * Uma sessão em tela cheia: só o terminal. Nome, status e ações ficam no
 * cabeçalho da aplicação, para não gastar altura do terminal com duas barras.
 */
export function FocusView({ session, requested, transportFactory, now, ref }: FocusViewProps) {
  if (!session) {
    return (
      <Empty className="h-full">
        <EmptyHeader>
          <EmptyMedia variant="icon">
            <TerminalSquareIcon />
          </EmptyMedia>
          <EmptyTitle>Sessão encerrada</EmptyTitle>
          <EmptyDescription>
            <span className="font-mono">{requested.name}</span> não existe mais em{" "}
            <span className="font-mono">{requested.sandboxId}</span>. Escolha outra sessão na barra lateral.
          </EmptyDescription>
        </EmptyHeader>
      </Empty>
    )
  }
  return <FocusSession key={session.key} session={session} transportFactory={transportFactory} now={now} ref={ref} />
}

function FocusSession({
  session,
  transportFactory,
  now,
  ref,
}: Omit<FocusViewProps, "session" | "requested"> & { session: SessionView }) {
  const terminalRef = useRef<TerminalHandle>(null)
  const fileInputRef = useRef<HTMLInputElement>(null)
  const touch = useIsTouch()
  const [dragging, setDragging] = useState(false)
  const upload = useAttachments(session.sandboxId, session.name, terminalRef)

  // Exposto ao App para o botão de anexar do cabeçalho e os atalhos de teclado.
  useImperativeHandle(ref, () => ({
    attach: () => fileInputRef.current?.click(),
    focusTerminal: () => terminalRef.current?.focus(),
  }))

  const onDrop = (event: DragEvent) => {
    event.preventDefault()
    setDragging(false)
    void upload(filesFrom(event.dataTransfer))
  }

  return (
    <div
      className="relative flex min-h-0 flex-1 flex-col"
      onPasteCapture={(e) => {
        const files = filesFrom(e.clipboardData)
        if (files.length > 0) {
          e.preventDefault()
          e.stopPropagation()
          void upload(files)
        }
      }}
      onDragEnter={(e) => {
        if (e.dataTransfer.types.includes("Files")) {
          setDragging(true)
        }
      }}
      onDragOver={(e) => e.preventDefault()}
      onDragLeave={(e) => {
        if (!e.currentTarget.contains(e.relatedTarget as Node | null)) {
          setDragging(false)
        }
      }}
      onDrop={onDrop}
    >
      <input
        ref={fileInputRef}
        type="file"
        multiple
        hidden
        onChange={(e) => {
          void upload(filesFrom(e.target))
          e.target.value = ""
        }}
      />
      <ControlStrip sandboxId={session.sandboxId} session={session.name} now={now} />
      <TerminalView
        ref={terminalRef}
        sandboxId={session.sandboxId}
        session={session.name}
        transportFactory={transportFactory}
        loginNotice={<LoginNotice sandboxId={session.sandboxId} session={session.name} />}
      />
      {touch && <TouchControls terminal={terminalRef} onAttach={() => fileInputRef.current?.click()} />}
      {dragging && (
        <div className="pointer-events-none absolute inset-2 flex items-center justify-center rounded-lg border-2 border-dashed border-primary bg-background/80 text-sm font-medium">
          Solte para anexar em {session.name}
        </div>
      )}
    </div>
  )
}

export default FocusView

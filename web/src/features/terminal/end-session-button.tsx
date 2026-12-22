import { useState } from "react"
import { XIcon } from "lucide-react"

import { Button } from "@/components/ui/button"
import { Spinner } from "@/components/ui/spinner"
import { Tooltip, TooltipContent, TooltipTrigger } from "@/components/ui/tooltip"
import { EndSessionDialog } from "@/features/sessions/end-session-dialog"
import { useEndingSessions } from "@/features/sessions/ending"
import type { SessionView } from "@/features/sessions/model"

/** Encerra a sessão em foco. Fica afastado dos vizinhos, que são de uso frequente. */
export function EndSessionButton({
  session,
  onEnded,
}: {
  session: SessionView
  onEnded: (session: SessionView) => void
}) {
  const [asked, setAsked] = useState<SessionView | null>(null)
  const ending = useEndingSessions().includes(session.key)
  return (
    <>
      <Tooltip disabled={ending}>
        <TooltipTrigger
          render={
            <Button
              variant="ghost"
              size="sm"
              aria-label={ending ? "Encerrando a sessão" : "Encerrar sessão"}
              // Não usa `disabled`, que tiraria o foco do teclado daqui.
              aria-disabled={ending}
              data-session-key={session.key}
              className="mx-1 px-1.5 text-muted-foreground hover:bg-destructive/10 hover:text-destructive focus-visible:text-destructive aria-disabled:opacity-50 @min-[60rem]/header:mx-3 @min-[60rem]/header:px-2.5 dark:hover:bg-destructive/20 pointer-coarse:h-11 pointer-coarse:min-w-11"
              onClick={() => !ending && setAsked(session)}
            >
              {ending ? <Spinner aria-hidden data-icon="inline-start" /> : <XIcon data-icon="inline-start" />}
              <span className="hidden @min-[60rem]/header:inline">Encerrar</span>
            </Button>
          }
        />
        <TooltipContent>Encerrar sessão: finaliza o agente e mantém os arquivos na sandbox.</TooltipContent>
      </Tooltip>
      <EndSessionDialog session={asked} onClose={() => setAsked(null)} onEnded={onEnded} />
    </>
  )
}

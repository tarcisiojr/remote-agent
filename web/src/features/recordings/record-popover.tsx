import { VideoIcon } from "lucide-react"

import { Button } from "@/components/ui/button"
import { Popover, PopoverContent, PopoverTrigger } from "@/components/ui/popover"
import { Spinner } from "@/components/ui/spinner"
import { usePanel, type PanelProps } from "@/features/header/use-panel"
import type { SessionRecording } from "@/lib/api"
import { DAY, formatDuration } from "@/lib/duration"
import { useRecordingSwitch } from "./use-recordings"

/** Explica o que a gravação guarda, antes de a pessoa começar. */
export function RecordPopover({
  ref,
  menu,
  sandboxId,
  session,
  state,
}: PanelProps & { sandboxId: string; session: string; state: SessionRecording }) {
  const [open, setOpen] = usePanel(ref)
  const { start } = useRecordingSwitch(sandboxId, session)
  const { keepDays, sessionMB } = state.policy
  return (
    <Popover open={open} onOpenChange={setOpen}>
      {!menu && (
        <PopoverTrigger
          render={
            <Button
              variant="ghost"
              size="sm"
              title="Gravar a sessão"
              className="pointer-coarse:h-11 pointer-coarse:min-w-11"
            >
              <VideoIcon data-icon="inline-start" />
              <span className="sr-only @min-[78rem]/header:not-sr-only">Gravar</span>
            </Button>
          }
        />
      )}
      <PopoverContent
        aria-label="Gravar a sessão"
        anchor={menu}
        finalFocus={menu}
        align="end"
        className="max-h-(--available-height) w-96 max-w-[calc(100vw-1rem)] gap-3 overflow-y-auto text-sm"
      >
        <h2 className="font-semibold">Gravar a sessão</h2>
        {state.available ? (
          <>
            <ul className="flex list-disc flex-col gap-1.5 pl-4 text-pretty">
              <li>Grava o que aparece na tela a partir de agora, com o que já está nela. As teclas não.</li>
              <li>Só você pode ver. Quem acompanha a sessão é avisado.</li>
              <li>
                Os valores das suas variáveis e das do time são apagados. Uma senha que a plataforma não conhece fica na
                gravação, se aparecer na tela.
              </li>
              <li>
                Some sozinha em {formatDuration(keepDays.value * DAY)}, e para ao chegar a {sessionMB.value} MB.
              </li>
            </ul>
            <Button
              className="self-start pointer-coarse:h-11"
              disabled={start.isPending}
              onClick={() => start.mutate(undefined, { onSuccess: () => setOpen(false) })}
            >
              {start.isPending && <Spinner data-icon="inline-start" />}
              Começar a gravar
            </Button>
          </>
        ) : (
          <p className="text-pretty text-muted-foreground">
            Esta instalação não tem um cofre de segredos para proteger as gravações. Fale com quem a administra.
          </p>
        )}
      </PopoverContent>
    </Popover>
  )
}

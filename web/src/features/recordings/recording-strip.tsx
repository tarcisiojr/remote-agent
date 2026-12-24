import { VideoIcon } from "lucide-react"

import { Button } from "@/components/ui/button"
import { untilText } from "@/lib/sharing"
import { useRecordingEnd, useRecordingSwitch, useSessionRecording } from "./use-recordings"

interface RecordingStripProps {
  sandboxId: string
  session: string
  /** A lista de sessões diz que esta está sendo gravada. */
  listed: boolean
  now: Date
}

/** Enquanto a sessão é gravada, diz isso acima do terminal, com como parar. */
export function RecordingStrip({ sandboxId, session, listed, now }: RecordingStripProps) {
  const { data } = useSessionRecording(sandboxId, session, { listed })
  const { stop } = useRecordingSwitch(sandboxId, session)
  useRecordingEnd(sandboxId, session)
  const current = data?.current
  // Na dúvida entre as duas respostas, a pessoa vê o aviso.
  if (!current && !(listed && !data)) {
    return null
  }
  return (
    <div className="flex flex-wrap items-center gap-2 border-b border-border px-3 py-1.5 text-sm">
      <VideoIcon aria-hidden className="size-4 shrink-0 text-destructive" />
      <p role="status" className="min-w-52 flex-1 text-pretty">
        <strong className="font-medium">Gravando esta sessão</strong>
        {current && ` desde ${untilText(current.startedAt, now)}`}. Só você pode ver a gravação.
      </p>
      <Button
        variant="outline"
        size="sm"
        className="pointer-coarse:h-11"
        disabled={stop.isPending}
        onClick={() => stop.mutate()}
      >
        Parar de gravar
      </Button>
    </div>
  )
}

import type { RefObject } from "react"
import { PlayIcon, Trash2Icon } from "lucide-react"

import { Button } from "@/components/ui/button"
import { Spinner } from "@/components/ui/spinner"
import type { SandboxView } from "../sessions/model"
import { useSandboxActions } from "./use-sandbox-actions"

/** O que houve com a sandbox cujo ambiente sumiu, e o que dá para fazer. */
export function LossNotice({ sandbox, header }: { sandbox: SandboxView; header?: RefObject<HTMLElement | null> }) {
  const { actions, pending, resume, askDelete, dialogs } = useSandboxActions(sandbox, header)
  const gone = sandbox.loss === "workspace"
  return (
    <div className="flex flex-col items-start gap-2 px-2 pt-1 pb-2">
      <p className="text-xs text-pretty break-words text-sidebar-foreground">{sandbox.lastError}</p>
      {!gone && actions.includes("resume") && (
        <Button
          variant="outline"
          size="sm"
          className="pointer-coarse:h-11"
          aria-label={`Retomar ${sandbox.label}`}
          disabled={pending}
          onClick={resume}
        >
          {pending ? <Spinner data-icon="inline-start" /> : <PlayIcon data-icon="inline-start" />}
          Retomar
        </Button>
      )}
      {gone && actions.includes("delete") && (
        <Button
          variant="outline"
          size="sm"
          className="pointer-coarse:h-11"
          aria-label={`Apagar ${sandbox.label}`}
          disabled={pending}
          onClick={askDelete}
        >
          {pending ? <Spinner data-icon="inline-start" /> : <Trash2Icon data-icon="inline-start" />}
          Apagar sandbox
        </Button>
      )}
      {dialogs}
    </div>
  )
}

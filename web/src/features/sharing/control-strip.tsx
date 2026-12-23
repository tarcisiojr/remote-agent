import { useEffect, useRef } from "react"
import { useMutation, useQueryClient } from "@tanstack/react-query"
import { KeyboardIcon } from "lucide-react"
import { toast } from "sonner"

import { Button } from "@/components/ui/button"
import { api, type SessionShare } from "@/lib/api"
import { queryKeys } from "@/lib/query-keys"
import { DRIVE_PROPOSED, untilText } from "@/lib/sharing"
import { toastError } from "@/lib/toast-error"
import { useGiveControl, useSessionShares } from "./use-sharing"

/** Enquanto outra pessoa está no controle, diz quem é, até quando e como retomar. */
export function ControlStrip({ sandboxId, session, now }: { sandboxId: string; session: string; now: Date }) {
  const { data } = useSessionShares(sandboxId, session)
  const queryClient = useQueryClient()
  const share = data?.shares.find((s) => s.control)
  useControlEnd(data?.shares)
  const renew = useGiveControl(sandboxId, session)
  const take = useMutation({
    mutationFn: (id: string) => api.takeControl(sandboxId, id),
    onError: toastError("Não foi possível retomar o controle"),
    onSettled: () => queryClient.invalidateQueries({ queryKey: queryKeys.sessionShares(sandboxId, session) }),
  })
  if (!share?.control || !data) {
    return null
  }
  const { name, control } = share
  const seconds = Math.min(DRIVE_PROPOSED, data.policy.driveSeconds.value)
  const left = (Date.parse(control.expiresAt) - now.getTime()) / 1000
  return (
    <div className="flex flex-wrap items-center gap-2 border-b border-border bg-primary/10 px-3 py-1.5 text-sm">
      <KeyboardIcon aria-hidden className="size-4 shrink-0 text-primary" />
      <p role="status" className="min-w-52 flex-1 text-pretty">
        <strong className="font-medium">
          {name} {control.connected ? "está no controle" : "pode assumir o controle"}
        </strong>{" "}
        até {untilText(control.expiresAt, now)}.{control.connected && " Digite para retomar."}
      </p>
      {left < seconds - 60 && (
        <Button
          variant="ghost"
          size="sm"
          className="pointer-coarse:h-11"
          disabled={renew.isPending}
          onClick={() => renew.mutate({ share, seconds })}
        >
          Mais tempo
        </Button>
      )}
      <Button
        variant="outline"
        size="sm"
        className="pointer-coarse:h-11"
        disabled={take.isPending}
        onClick={() => take.mutate(share.id)}
      >
        {control.connected ? "Retomar o controle" : "Cancelar"}
      </Button>
    </div>
  )
}

/** Avisa quando o controle volta, por qualquer motivo, se a pessoa chegou a assumi-lo. */
function useControlEnd(shares: SessionShare[] | undefined) {
  const last = useRef<{ share: SessionShare; taken: boolean }>(undefined)
  useEffect(() => {
    if (!shares) {
      return
    }
    const current = shares.find((s) => s.control)
    const before = last.current
    const same = before?.share.id === current?.id
    last.current = current && { share: current, taken: !!current.control?.connected || (same && !!before?.taken) }
    if (before?.taken && !same) {
      toast.info("O controle da sessão voltou para você", {
        description: `Confira o que ${before.share.name} fez. Na dúvida, troque as senhas e chaves que a sandbox alcança.`,
      })
    }
  }, [shares])
}

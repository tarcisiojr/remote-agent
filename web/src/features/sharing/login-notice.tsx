import { EyeIcon } from "lucide-react"

import { Button } from "@/components/ui/button"
import { useSessionShares, useStopSharing } from "./use-sharing"

/** Junto do pedido de login: o link e o código aparecem também para quem acompanha. */
export function LoginNotice({ sandboxId, session }: { sandboxId: string; session: string }) {
  const { data } = useSessionShares(sandboxId, session)
  const stop = useStopSharing(sandboxId, session)
  const shares = data?.shares ?? []
  if (shares.length === 0) {
    return null
  }
  const who = shares.length === 1 ? `${shares[0].name} pode` : `${shares.length} pessoas podem`
  return (
    <div role="status" className="flex items-center gap-2 border-b border-border px-3 py-1.5 text-sm">
      <EyeIcon aria-hidden className="size-4 shrink-0 text-muted-foreground" />
      <span className="min-w-0 flex-1">{who} ver o link e o código de login nesta tela.</span>
      <Button
        variant="outline"
        size="sm"
        className="pointer-coarse:h-11"
        disabled={stop.isPending}
        onClick={() => stop.mutate(undefined)}
      >
        Parar de compartilhar
      </Button>
    </div>
  )
}

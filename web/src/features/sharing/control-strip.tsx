import { useEffect, useRef, type RefObject } from "react"
import { useMutation, useQueryClient } from "@tanstack/react-query"
import { KeyboardIcon } from "lucide-react"
import { toast } from "sonner"

import {
  AlertDialog,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from "@/components/ui/alert-dialog"
import { Button } from "@/components/ui/button"
import { Spinner } from "@/components/ui/spinner"
import { api, type SessionShare } from "@/lib/api"
import { queryKeys } from "@/lib/query-keys"
import { DRIVE_ASK, DRIVE_PROPOSED, untilText } from "@/lib/sharing"
import { toastError } from "@/lib/toast-error"
import { useGiveControl, useSessionShares } from "./use-sharing"

/** Enquanto outra pessoa está no controle, diz quem é, até quando e como retomar. */
export function ControlStrip({ sandboxId, session, now }: { sandboxId: string; session: string; now: Date }) {
  const { data } = useSessionShares(sandboxId, session)
  const queryClient = useQueryClient()
  const text = useRef<HTMLParagraphElement>(null)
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
      <p ref={text} tabIndex={-1} role="status" className="min-w-52 flex-1 text-pretty outline-hidden">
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
      <StillThere
        share={share}
        session={session}
        sandboxId={sandboxId}
        taking={take.isPending}
        onTake={() => take.mutate(share.id)}
        after={text}
      />
    </div>
  )
}

/**
 * Pergunta se o dono continua ali, antes de o servidor encerrar o controle por ausência. Tira o foco do terminal e
 * não o devolve a ele: a tecla que responde não pode virar uma tecla da sessão, que retomaria o controle.
 */
function StillThere({
  share,
  sandboxId,
  session,
  taking,
  onTake,
  after,
}: {
  share: SessionShare
  sandboxId: string
  session: string
  taking: boolean
  onTake: () => void
  /** Recebe o foco depois da resposta. Sem nada clicável dentro: o diálogo focaria o botão, e um Enter segurado o apertaria. */
  after: RefObject<HTMLElement | null>
}) {
  const here = useRef<HTMLButtonElement>(null)
  const queryClient = useQueryClient()
  // O mesmo aviso de uso do login. Só a lista nova fecha a pergunta: é o servidor que decide.
  const stay = useMutation({
    mutationFn: async () => {
      await api.touchLogin()
      await queryClient.invalidateQueries({ queryKey: queryKeys.sessionShares(sandboxId, session) })
    },
    onError: toastError("Não foi possível avisar que você está aqui"),
  })
  const { idleIn, connected } = share.control ?? {}
  const answer = () => {
    if (!stay.isPending) stay.mutate()
  }
  return (
    <AlertDialog open={idleIn !== undefined && idleIn <= DRIVE_ASK} onOpenChange={(open) => !open && answer()}>
      <AlertDialogContent initialFocus={here} finalFocus={after}>
        <AlertDialogHeader>
          <AlertDialogTitle>Você ainda está aí?</AlertDialogTitle>
          <AlertDialogDescription>
            {share.name} {connected ? "está digitando" : "pode digitar"} nesta sessão com as suas contas. Sem resposta,
            o controle volta para você em menos de um minuto.
          </AlertDialogDescription>
        </AlertDialogHeader>
        <AlertDialogFooter>
          <Button variant="outline" className="pointer-coarse:h-11" disabled={taking} onClick={onTake}>
            {connected ? "Retomar o controle" : "Cancelar a oferta"}
          </Button>
          <Button ref={here} className="pointer-coarse:h-11" aria-disabled={stay.isPending} onClick={answer}>
            {stay.isPending && <Spinner data-icon="inline-start" />}
            Estou aqui
          </Button>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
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

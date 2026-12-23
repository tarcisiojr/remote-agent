import { useEffect, useRef, useState, type RefObject } from "react"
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
  const rest = useRef<HTMLParagraphElement>(null)
  const share = data?.shares.find((s) => s.control)
  useControlEnd(data?.shares)
  const renew = useGiveControl(sandboxId, session)
  const take = useMutation({
    mutationFn: (id: string) => api.takeControl(sandboxId, id),
    onError: toastError("Não foi possível retomar o controle"),
    onSettled: () => queryClient.invalidateQueries({ queryKey: queryKeys.sessionShares(sandboxId, session) }),
  })
  // Fica na página depois que a faixa sai: sem ele, o fim do controle devolveria o foco ao terminal.
  const resting = (
    <p ref={rest} tabIndex={-1} className="sr-only">
      {share ? `Quem conduz: ${share.name}` : "Ninguém mais conduz a sessão"}
    </p>
  )
  if (!share?.control || !data) {
    return resting
  }
  const { name, control } = share
  const seconds = Math.min(DRIVE_PROPOSED, data.policy.driveSeconds.value)
  const left = (Date.parse(control.expiresAt) - now.getTime()) / 1000
  const strip = (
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
      <StillThere
        key={share.id}
        share={share}
        session={session}
        sandboxId={sandboxId}
        taking={take.isPending}
        onTake={() => !take.isPending && take.mutate(share.id)}
        after={rest}
      />
    </div>
  )
  return (
    <>
      {resting}
      {strip}
    </>
  )
}

/**
 * Pergunta se o dono continua ali, antes de o servidor encerrar o controle por ausência. Tira o foco do terminal e
 * não o devolve a ele, nem quando o controle acaba com ela aberta: a tecla que responde não pode virar uma tecla da
 * sessão, que retomaria o controle ou enviaria a linha que a outra pessoa deixou.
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
  /**
   * Recebe o foco depois. Precisa continuar na página sem a faixa, e não ter nada clicável dentro: o diálogo focaria o
   * botão, e um Enter segurado o apertaria.
   */
  after: RefObject<HTMLElement | null>
}) {
  const here = useRef<HTMLButtonElement>(null)
  const queryClient = useQueryClient()
  const popup = useRef<HTMLDivElement>(null)
  const { idleIn, connected } = share.control ?? {}
  const due = idleIn !== undefined && idleIn <= DRIVE_ASK
  // Aberta, a pergunta espera a escolha: chegar aos botões com o Tab já conta como uso, e a fecharia no caminho.
  const [asking, setAsking] = useState(due)
  const [answered, setAnswered] = useState(false)
  if (due && !asking) {
    setAsking(true)
    setAnswered(false)
  }
  // Só a lista nova a fecha: é o servidor que decide. Respondida em outra aba, ela some daqui.
  useEffect(() => {
    const here = document.hasFocus() && popup.current?.contains(document.activeElement)
    if (idleIn !== undefined && idleIn > DRIVE_ASK && (answered || !here)) {
      setAsking(false)
    }
  }, [idleIn, answered])
  // O mesmo aviso de uso do login.
  const stay = useMutation({
    mutationFn: async () => {
      await api.touchLogin()
      await queryClient.invalidateQueries({ queryKey: queryKeys.sessionShares(sandboxId, session) })
    },
    onSuccess: () => setAnswered(true),
    onError: toastError("Não foi possível avisar que você está aqui"),
  })
  const answer = () => {
    if (!stay.isPending) stay.mutate()
  }
  return (
    <AlertDialog open={asking} onOpenChange={(open) => !open && answer()}>
      <AlertDialogContent ref={popup} initialFocus={here} finalFocus={after}>
        <AlertDialogHeader>
          <AlertDialogTitle>Você ainda está aí?</AlertDialogTitle>
          <AlertDialogDescription>
            {share.name} {connected ? "está digitando" : "pode digitar"} nesta sessão com as suas contas.{" "}
            {due
              ? "Sem resposta, o controle volta para você em menos de um minuto."
              : "Se você se afastar, o controle volta para você."}
          </AlertDialogDescription>
        </AlertDialogHeader>
        <AlertDialogFooter>
          <Button variant="outline" className="pointer-coarse:h-11" aria-disabled={taking} onClick={onTake}>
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

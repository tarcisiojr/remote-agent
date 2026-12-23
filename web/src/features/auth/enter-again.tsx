import { useEffect, useRef } from "react"
import { Dialog } from "@base-ui/react/dialog"
import { useQuery, useQueryClient } from "@tanstack/react-query"
import { toast } from "sonner"

import { Button } from "@/components/ui/button"
import { DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog"
import { KEEP_OPEN } from "@/lib/keep-open"
import { queryKeys } from "@/lib/query-keys"
import { LoginForms } from "./login-screen"
import { loginTimeQuery } from "./login-watch"

const MINUTE = 60_000

/** Entrar de novo por cima da tela, sem perder o que está nela. */
export function EnterAgain({
  held,
  onHold,
  onClose,
}: {
  /** Há algo aqui que a pessoa ainda precisa guardar: só fecha quando ela disser que guardou. */
  held: boolean
  onHold: (held: boolean) => void
  onClose: () => void
}) {
  const queryClient = useQueryClient()
  const { data } = useQuery(loginTimeQuery)
  const before = useRef(data?.endsAt)
  const close = useRef(onClose)
  useEffect(() => {
    close.current = onClose
  })

  // Quem entra pelo provedor termina em outra aba: ao voltar, esta confere.
  useEffect(() => {
    const check = () => {
      if (document.visibilityState !== "visible") return
      void queryClient.invalidateQueries({ queryKey: queryKeys.me })
      void queryClient.invalidateQueries({ queryKey: queryKeys.loginTime })
    }
    window.addEventListener("focus", check)
    document.addEventListener("visibilitychange", check)
    return () => {
      window.removeEventListener("focus", check)
      document.removeEventListener("visibilitychange", check)
    }
  }, [queryClient])
  useEffect(() => {
    if (!data || held) return
    before.current ??= data.endsAt
    if (data.endsAt - before.current < MINUTE) return
    toast.success("Login renovado")
    close.current()
  }, [data, held])

  // O aviso que abriu esta tela devolve o foco, ao sumir, ao campo que ela cobre.
  const popup = useRef<HTMLDivElement>(null)
  useEffect(() => {
    let last: HTMLElement | null = null
    const hold = ({ target }: FocusEvent) => {
      if (!(target instanceof HTMLElement) || !popup.current) return
      if (popup.current.contains(target)) last = target
      else (last?.isConnected ? last : popup.current).focus()
    }
    document.addEventListener("focusin", hold)
    return () => document.removeEventListener("focusin", hold)
  }, [])

  return (
    // O diálogo do projeto não fecha com este aberto, e este precisa fechar.
    <Dialog.Root open onOpenChange={(open) => !open && !held && onClose()}>
      <DialogContent ref={popup} showCloseButton={false} className="gap-6 p-6" {...{ [KEEP_OPEN]: "" }}>
        <DialogHeader>
          <DialogTitle>Entre de novo para renovar o login</DialogTitle>
          <DialogDescription>
            Esta tela continua como está, com o que você escreveu nela, se você entrar antes de o login acabar.
          </DialogDescription>
        </DialogHeader>
        <LoginForms
          otherTab
          onHold={onHold}
          onEntered={() => {
            // Só fecha com o prazo novo: com o antigo, o aviso apareceria de novo.
            void queryClient.invalidateQueries({ queryKey: queryKeys.loginTime }).then(() => close.current())
          }}
        />
        {!held && (
          <Button variant="ghost" className="pointer-coarse:h-11" onClick={onClose}>
            Agora não
          </Button>
        )}
      </DialogContent>
    </Dialog.Root>
  )
}

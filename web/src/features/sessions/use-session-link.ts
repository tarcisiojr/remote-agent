import { useEffect, useRef } from "react"
import { toast } from "sonner"

import { allows } from "@/lib/permissions"
import { rememberLink, sessionHash, takeLink, type AppLink } from "@/lib/session-link"
import type { SandboxView, SessionView } from "./model"

interface Options {
  /** A lista de sandboxes já chegou. */
  ready: boolean
  sandboxes: SandboxView[]
  /** Sessão em foco, refletida no endereço. */
  focused: AppLink | null
  onOpen: (session: SessionView) => void
  /** O endereço é o de um convite. */
  onWatch: (shareId: string) => void
  /** O endereço é o de um trabalho oferecido. */
  onReceive: (handoffId: string) => void
  /** O endereço é o de uma tarefa dividida. */
  onDivided: (splitId: string) => void
}

/** Abre a sessão do endereço e mantém o endereço na sessão em foco. */
export function useSessionLink({ ready, sandboxes, focused, onOpen, onWatch, onReceive, onDivided }: Options) {
  const follow = useRef(() => {})
  useEffect(() => {
    follow.current = () => {
      const link = ready ? takeLink() : null
      if (!link) return
      if ("shareId" in link) {
        onWatch(link.shareId)
        return
      }
      if ("handoffId" in link) {
        onReceive(link.handoffId)
        return
      }
      if ("splitId" in link) {
        onDivided(link.splitId)
        return
      }
      const sandbox = sandboxes.find((s) => s.id === link.sandboxId)
      const session = sandbox?.sessions.find((s) => s.name === link.name) ?? sandbox?.sessions[0]
      if (session) onOpen(session)
      else if (sandbox && !allows(sandbox, "sandbox:open"))
        toast.info(`Só ${sandbox.ownerName || "o dono"} abre ${sandbox.label}`, {
          description: "O terminal usa a conta e as variáveis de quem criou a sandbox.",
        })
      else if (sandbox)
        toast.info(`${sandbox.label} não tem sessão aberta`, {
          description: "Se ela estiver suspensa, retome para continuar a conversa.",
        })
      else toast.error("Sessão não encontrada", { description: "A sandbox foi apagada ou é de outra pessoa." })
    }
  })
  useEffect(() => follow.current(), [ready])
  useEffect(() => {
    const onHash = () => {
      rememberLink(window.location.hash)
      follow.current()
    }
    window.addEventListener("hashchange", onHash)
    return () => window.removeEventListener("hashchange", onHash)
  }, [])

  const hash = focused ? sessionHash(focused) : ""
  useEffect(() => {
    if (ready && window.location.hash !== hash) {
      window.history.replaceState(null, "", hash || window.location.pathname)
    }
  }, [ready, hash])
}

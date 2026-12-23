import { useCallback, useEffect, useRef } from "react"
import { useQuery, useQueryClient } from "@tanstack/react-query"
import { toast } from "sonner"

import { api, ApiError, type LoginTime } from "@/lib/api"
import { queryKeys } from "@/lib/query-keys"

const SECOND = 1000
const MINUTE = 60 * SECOND
const HOUR = 60 * MINUTE
/** Quanto antes do fim a tela avisa. */
const LEAD = 5 * MINUTE
/** Uma resposta mais velha que isto é conferida antes de avisar: outra aba pode ter renovado o login. */
const FRESH = 10 * SECOND
const TOAST = "login-end"
/** O que só uma pessoa faz. Mexer o mouse não conta: basta esbarrar na mesa. */
const ACTIVITY = ["pointerdown", "keydown", "input", "wheel", "touchmove"] as const

const CLOCK = new Intl.DateTimeFormat("pt-BR", { hour: "2-digit", minute: "2-digit" })

interface LoginEnd {
  endsAt: number
  /** Infinito sem limite de tempo sem uso. */
  idleAt: number
  idleFor: number
}

/** Passa os prazos para o relógio deste computador, que pode estar errado. */
function untilWhen({ endsIn, idleIn, idleSeconds }: LoginTime): LoginEnd {
  const now = Date.now()
  return {
    endsAt: now + endsIn * SECOND,
    idleAt: idleIn === undefined ? Infinity : now + idleIn * SECOND,
    idleFor: idleSeconds * SECOND,
  }
}

/** O prazo do login, no relógio deste computador. */
export const loginTimeQuery = {
  queryKey: queryKeys.loginTime,
  queryFn: async () => untilWhen(await api.getLoginTime()),
}

const loginEnded = (err: unknown) => err instanceof ApiError && err.code === "unauthenticated"

/** Quando qualquer consulta é recusada por falta de login, confere quem está conectado, e a tela de login aparece. */
export function useLoginEnd() {
  const queryClient = useQueryClient()
  useEffect(
    () =>
      queryClient.getQueryCache().subscribe((event) => {
        if (event.type !== "updated" || event.query.queryKey[0] === queryKeys.me[0]) return
        const { action } = event
        if ((action.type !== "failed" && action.type !== "error") || !loginEnded(action.error)) return
        const me = queryClient.getQueryState(queryKeys.me)
        if (me?.status === "success" && me.fetchStatus === "idle") {
          void queryClient.invalidateQueries({ queryKey: queryKeys.me })
        }
      }),
    [queryClient]
  )
}

/** Conta ao servidor que a pessoa está usando, no máximo uma vez por minuto. Devolve como dizer isso já. */
function useActivity(): () => void {
  const queryClient = useQueryClient()
  const timer = useRef<number>(undefined)
  const last = useRef(-Infinity)
  const send = useCallback(() => {
    window.clearTimeout(timer.current)
    timer.current = undefined
    last.current = Date.now()
    api.touchLogin().then(
      (time) => queryClient.setQueryData(queryKeys.loginTime, untilWhen(time)),
      // A consulta do prazo descobre se o login acabou; uma falha de rede, o próximo uso resolve.
      () => queryClient.invalidateQueries({ queryKey: queryKeys.loginTime })
    )
  }, [queryClient])
  useEffect(() => {
    const used = () => {
      if (timer.current !== undefined) return
      const wait = last.current + MINUTE - Date.now()
      if (wait <= 0) send()
      // O último uso também conta, e não só o que abriu o minuto.
      else timer.current = window.setTimeout(send, wait)
    }
    const options = { capture: true, passive: true }
    ACTIVITY.forEach((name) => window.addEventListener(name, used, options))
    return () => {
      ACTIVITY.forEach((name) => window.removeEventListener(name, used, options))
      window.clearTimeout(timer.current)
      timer.current = undefined
    }
  }, [send])
  return send
}

/** Mantém o login de quem está usando e avisa antes de ele acabar. `entering`: a pessoa está entrando de novo. */
export function LoginWatch({ entering, onEnterAgain }: { entering: boolean; onEnterAgain: () => void }) {
  const touch = useActivity()
  // A organização pode ter diminuído o prazo.
  const { data, dataUpdatedAt, refetch } = useQuery({ ...loginTimeQuery, refetchInterval: LEAD })
  /** O fim de que a pessoa já foi avisada: quem fechou o aviso não o vê de novo. */
  const warned = useRef(0)
  /** Só o que foi mostrado: o sonner dispensa no quadro seguinte, e levaria junto um aviso que nascesse até lá. */
  const dismiss = useCallback(() => {
    if (warned.current) toast.dismiss(TOAST)
    warned.current = 0
  }, [])
  const enterAgain = useRef(onEnterAgain)
  useEffect(() => {
    enterAgain.current = onEnterAgain
  })

  // O clique que abre a tela de entrar já fecha o aviso: quem desiste dela precisa dele de volta.
  // Fechar de novo aqui, um instante depois, levaria junto o que acabou de voltar.
  useEffect(() => {
    if (entering) warned.current = 0
  }, [entering])

  useEffect(() => {
    if (!data) return
    const idle = data.idleAt < data.endsAt
    const end = Math.min(data.idleAt, data.endsAt)
    const lead = idle ? Math.min(LEAD, data.idleFor / 3) : LEAD
    let timer: number
    const tick = () => {
      const now = Date.now()
      const due = now >= end - lead
      if (!due) {
        dismiss()
      } else if (now >= end || now - dataUpdatedAt > FRESH) {
        void refetch()
      } else if (!entering && Math.abs(end - warned.current) > FRESH) {
        warned.current = end
        warn(idle, end, idle ? touch : () => enterAgain.current())
      }
      const next = !due ? end - lead - now : now < end ? end - now : FRESH
      // setTimeout não conta mais que 24 dias.
      timer = window.setTimeout(tick, Math.min(Math.max(next, SECOND), HOUR))
    }
    tick()
    return () => window.clearTimeout(timer)
  }, [data, dataUpdatedAt, entering, refetch, touch, dismiss])

  useEffect(() => dismiss, [dismiss])
  return null
}

function warn(idle: boolean, end: number, onClick: () => void) {
  const at = CLOCK.format(end)
  toast.warning(idle ? `Sem uso, seu login acaba às ${at}` : `Seu login acaba às ${at}`, {
    id: TOAST,
    duration: Infinity,
    // Fica até a pessoa agir, e pode estar sobre o terminal.
    closeButton: true,
    classNames: { actionButton: "pointer-coarse:h-11! pointer-coarse:px-4!", closeButton: "pointer-coarse:size-8!" },
    description: "O que você estiver escrevendo aqui se perde quando ele acabar. Os agentes continuam nas sandboxes.",
    action: { label: idle ? "Continuar" : "Entrar de novo", onClick },
  })
}

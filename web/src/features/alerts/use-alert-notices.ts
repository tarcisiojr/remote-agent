import { useEffect, useRef, useState } from "react"
import { toast } from "sonner"

import { useProductName } from "@/features/auth/use-product-name"
import { alertedSessions, type SessionView } from "@/features/sessions/model"
import { ALERT_LABEL } from "@/lib/session-alert"

const STORAGE_KEY = "remote-agents:notify"

function readPreference(): boolean {
  try {
    return localStorage.getItem(STORAGE_KEY) === "on"
  } catch {
    return false
  }
}

/** Preferência de receber notificações do sistema com a aba em segundo plano. */
export function useBrowserNotices() {
  const supported = "Notification" in window
  const [wanted, setWanted] = useState(readPreference)
  const [permission, setPermission] = useState(() => (supported ? Notification.permission : "denied"))

  const setEnabled = async (on: boolean) => {
    if (on && Notification.permission === "default") {
      setPermission(await Notification.requestPermission())
    }
    setWanted(on)
    try {
      localStorage.setItem(STORAGE_KEY, on ? "on" : "off")
    } catch {
      // storage bloqueado: a escolha vale só nesta aba
    }
  }
  return {
    supported,
    blocked: supported && permission === "denied",
    enabled: wanted && permission === "granted",
    setEnabled,
  }
}

/**
 * Avisa uma vez sobre cada alerta novo: no canto da tela ou, com a aba em
 * segundo plano, pelo sistema. Também conta os que esperam no título da aba.
 */
export function useAlertNotices(
  sessions: SessionView[],
  options: { ready: boolean; focusedKey: string | null; browser: boolean; onOpen: (s: SessionView) => void }
) {
  const { ready, focusedKey, browser, onOpen } = options
  const productName = useProductName()
  const known = useRef<Set<string> | null>(null)
  const alerts = alertedSessions(sessions)
  const waiting = alerts.filter((s) => s.alert?.waiting).length

  useEffect(() => {
    document.title = waiting > 0 ? `(${waiting}) ${productName}` : productName
  }, [waiting, productName])

  useEffect(() => {
    if (!ready) {
      return
    }
    const current = new Set(alerts.map(noticeId))
    const before = known.current
    known.current = current
    // Ao abrir a página, o sino já mostra o que havia: nada de uma chuva de avisos.
    if (!before) {
      return
    }
    for (const s of alerts) {
      if (!before.has(noticeId(s))) {
        notify(s, { focusedKey, browser, onOpen })
      }
    }
  })
}

function noticeId(s: SessionView): string {
  return `${s.key}@${s.alert?.at?.getTime() ?? s.alert?.kind}`
}

function notify(
  s: SessionView,
  { focusedKey, browser, onOpen }: { focusedKey: string | null; browser: boolean; onOpen: (s: SessionView) => void }
) {
  if (!s.alert) {
    return
  }
  const title = `${s.label}: ${ALERT_LABEL[s.alert.kind]}`
  if (document.hidden && browser) {
    try {
      const notice = new Notification(title, { body: s.alert.text, tag: s.key })
      notice.onclick = () => {
        window.focus()
        onOpen(s)
        notice.close()
      }
      return
    } catch {
      // alguns navegadores móveis só notificam por service worker: avisa na página
    }
  }
  // Quem está olhando a sessão já vê o pedido; "terminou" não interrompe ninguém.
  // A sugestão na sessão em foco já tem o aviso do cabeçalho.
  const away = document.hidden && s.alert.kind !== "suggestion"
  if (s.alert.waiting && (away || s.key !== focusedKey)) {
    toast(title, {
      id: s.key,
      description: s.alert.text || undefined,
      action: { label: "Abrir", onClick: () => onOpen(s) },
    })
  }
}

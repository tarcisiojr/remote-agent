/** Marca o que abre por cima de um formulário sem ser um jeito de sair dele. */
export const KEEP_OPEN = "data-keep-open"

interface CloseDetails {
  reason: string
  event: Event
  cancel: () => void
}

const inToast = (target: EventTarget | null) =>
  target instanceof Element && target.closest("[data-sonner-toaster]") !== null

/**
 * Clicar num aviso, ou entrar de novo por cima da tela, não é sair do formulário aberto
 * embaixo: fechá-lo perderia o que a pessoa escreveu.
 */
export function keepOpen<D extends CloseDetails>(onOpenChange?: (open: boolean, details: D) => void) {
  return (open: boolean, details: D) => {
    const { reason, event } = details
    const away = reason === "outside-press" || reason === "focus-out" || reason === "escape-key"
    const toast = inToast(event.target) || inToast((event as FocusEvent).relatedTarget ?? null)
    if (!open && away && (toast || document.querySelector(`[${KEEP_OPEN}]`))) {
      details.cancel()
      return
    }
    onOpenChange?.(open, details)
  }
}

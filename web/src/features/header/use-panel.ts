import { useImperativeHandle, useState, type Ref, type RefObject } from "react"

/** Abre de fora um painel do cabeçalho, quando a ação dele está no menu "…". */
export interface PanelHandle {
  open: () => void
}

export interface PanelProps {
  ref?: Ref<PanelHandle>
  /** Botão do menu "…", quando a ação está nele: o painel abre e devolve o foco ali. */
  menu?: RefObject<HTMLButtonElement | null>
}

/** Estado do painel. Ele continua montado quando a ação vai para o menu, e nada do que foi digitado se perde. */
export function usePanel(ref?: Ref<PanelHandle>) {
  const [open, setOpen] = useState(false)
  useImperativeHandle(ref, () => ({ open: () => setOpen(true) }), [])
  return [open, setOpen] as const
}

import { useLayoutEffect, useState, type RefObject } from "react"

/** Ações do cabeçalho que podem ir para o menu "…". Encerrar nunca vai. */
export type HeaderAction =
  "alerts" | "changes" | "overview" | "attach" | "merge-request" | "share" | "record" | "editor" | "shortcuts"

/**
 * Largura do cabeçalho, em px, a partir da qual cada ação fica à vista, da mais
 * usada para a menos usada. As contas são para o toque, em que cada botão ocupa
 * 44 px, e deixam o título com pelo menos 12 letras.
 */
const FITS: [HeaderAction, number][] = [
  ["alerts", 360],
  ["changes", 440],
  ["overview", 500],
  ["attach", 560],
  ["merge-request", 620],
  ["share", 680],
  ["record", 740],
  ["editor", 800],
  ["shortcuts", 860],
]

/** Fora do terminal só há o título da tela, e o seletor de modo cabe antes. */
export const PLAIN_FITS = 480
/** Daqui em diante as ações têm texto. As classes `@min-[60rem]/header` usam a mesma medida. */
export const LABELS_FIT = 960

const STEPS = [...FITS.map(([, width]) => width), PLAIN_FITS, LABELS_FIT].sort((a, b) => a - b)

/** Separa as ações disponíveis entre as que ficam à vista e as que vão para o menu. */
export function placeActions(width: number, available: HeaderAction[]) {
  const actions = FITS.filter(([action]) => available.includes(action))
  const menu = actions.filter(([, min]) => width < min).map(([action]) => action)
  // O botão do menu ocupa o lugar de uma ação: esconder uma só não ganha espaço.
  return menu.length > 1 ? menu : []
}

/** O maior degrau que cabe na largura; 0 abaixo de todos. */
export function stepOf(width: number): number {
  return STEPS.findLast((step) => width >= step) ?? 0
}

/**
 * Acompanha a largura do próprio cabeçalho, e não a da janela: a barra lateral
 * aberta muda a conta. Só avisa ao passar de um degrau para outro.
 */
export function useHeaderSpace(header: RefObject<HTMLElement | null>): number {
  const [step, setStep] = useState(LABELS_FIT)
  useLayoutEffect(() => {
    const element = header.current
    if (!element || typeof ResizeObserver === "undefined") {
      return
    }
    const measure = () => setStep(stepOf(element.offsetWidth))
    measure()
    const observer = new ResizeObserver(measure)
    observer.observe(element)
    return () => observer.disconnect()
  }, [header])
  return step
}

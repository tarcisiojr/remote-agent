import type { Terminal } from "@xterm/xterm"

/** Menor letra que ainda se lê: abaixo disto a tela rola. */
export const MIN_FONT = 11
const MAX_FONT = 16

interface Size {
  width: number
  height: number
}

/**
 * A maior letra com que a tela do dono cabe na área. `cell` é o tamanho de uma
 * célula para cada pixel de letra. Se nem a menor couber, a área rola.
 */
export function fitFont(screen: { cols: number; rows: number }, area: Size, cell: Size): number {
  const fits = Math.min(area.width / (screen.cols * cell.width), area.height / (screen.rows * cell.height))
  return Number.isFinite(fits) ? Math.max(MIN_FONT, Math.min(MAX_FONT, Math.floor(fits * 2) / 2)) : MIN_FONT
}

/** Muda a letra do terminal, já aberto em `host`, para a tela gravada ou de outra pessoa caber em `area`. */
export function fitTerminal(term: Terminal, area: HTMLElement, host: HTMLElement) {
  const screen = host.querySelector<HTMLElement>(".xterm-screen")
  const size = term.options.fontSize
  if (!screen || !size || area.clientWidth === 0) {
    return
  }
  const cell = { width: screen.clientWidth / term.cols / size, height: screen.clientHeight / term.rows / size }
  const style = getComputedStyle(area)
  const inner = {
    width: area.clientWidth - parseFloat(style.paddingLeft) - parseFloat(style.paddingRight),
    height: area.clientHeight - parseFloat(style.paddingTop) - parseFloat(style.paddingBottom),
  }
  const next = fitFont(term, inner, cell)
  if (next !== size) {
    term.options.fontSize = next
  }
}

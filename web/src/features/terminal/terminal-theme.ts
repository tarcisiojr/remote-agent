import type { ITheme } from "@xterm/xterm"

/**
 * Converte uma cor CSS qualquer (inclusive oklch) em rgb(), que o xterm entende,
 * desenhando-a num canvas de 1 pixel. Devolve undefined se o navegador não suportar.
 */
function toRgb(color: string, ctx: CanvasRenderingContext2D | null): string | undefined {
  if (!color || !ctx) {
    return undefined
  }
  ctx.clearRect(0, 0, 1, 1)
  ctx.fillStyle = color
  ctx.fillRect(0, 0, 1, 1)
  const [r, g, b] = ctx.getImageData(0, 0, 1, 1).data
  return `rgb(${r}, ${g}, ${b})`
}

/** Monta o tema do xterm a partir dos tokens --terminal-* do tema ativo. */
export function readTerminalTheme(root: HTMLElement = document.documentElement): ITheme {
  const style = getComputedStyle(root)
  const ctx = document.createElement("canvas").getContext("2d", { willReadFrequently: true })
  const read = (name: string) => toRgb(style.getPropertyValue(name).trim(), ctx)
  return {
    background: read("--terminal-background"),
    foreground: read("--terminal-foreground"),
    cursor: read("--terminal-cursor"),
    cursorAccent: read("--terminal-background"),
    selectionBackground: read("--terminal-selection"),
  }
}

import type { ITerminalOptions, ITheme } from "@xterm/xterm"

export const TERMINAL_FONT = '"Geist Mono Variable", ui-monospace, monospace'

/**
 * Opções do xterm para a sessão. No toque rola-se com o dedo, então a faixa
 * da barra de rolagem encolhe e sobra coluna para o texto.
 *
 * @example new Terminal(terminalOptions(isTouch(), readTerminalTheme()))
 */
export function terminalOptions(touch: boolean, theme: ITheme): ITerminalOptions {
  return {
    fontFamily: TERMINAL_FONT,
    fontSize: 13,
    lineHeight: 1.15,
    cursorBlink: true,
    scrollback: 5000,
    macOptionIsMeta: true,
    // Garante leitura se o tema da empresa clarear o fundo do terminal.
    minimumContrastRatio: 4.5,
    // Fora do toque a chave fica de fora: com "undefined" o xterm perde o
    // padrão e quebra ao abrir.
    ...(touch ? { overviewRuler: { width: 1 } } : {}),
    theme,
  }
}

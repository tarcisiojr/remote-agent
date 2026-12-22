/**
 * Atalhos globais da interface. Todos usam Ctrl+Shift para não colidir com o
 * terminal (Ctrl+letra pertence ao shell/tmux) nem com o navegador (Cmd no macOS).
 */

export type ShortcutAction =
  "next-session" | "previous-session" | "overview" | "focus" | "attach" | "next-alert" | "go-to"

type KeyLike = Pick<KeyboardEvent, "key" | "ctrlKey" | "shiftKey" | "altKey" | "metaKey">

const BINDINGS: Record<string, ShortcutAction> = {
  arrowdown: "next-session",
  arrowup: "previous-session",
  o: "overview",
  f: "focus",
  a: "attach",
  l: "next-alert",
  // Livre no shell e nos atalhos padrão dos agentes (Claude Code e OpenCode).
  k: "go-to",
}

/** Descrição dos atalhos para exibir na interface. */
export const SHORTCUT_HINTS: Record<ShortcutAction, string[]> = {
  "next-session": ["Ctrl", "Shift", "↓"],
  "previous-session": ["Ctrl", "Shift", "↑"],
  overview: ["Ctrl", "Shift", "O"],
  focus: ["Ctrl", "Shift", "F"],
  attach: ["Ctrl", "Shift", "A"],
  "next-alert": ["Ctrl", "Shift", "L"],
  "go-to": ["Ctrl", "Shift", "K"],
}

/** Identifica a ação de um evento de teclado, ou null se não for atalho da interface. */
export function matchShortcut(event: KeyLike): ShortcutAction | null {
  if (!event.ctrlKey || !event.shiftKey || event.altKey || event.metaKey) {
    return null
  }
  return BINDINGS[event.key.toLowerCase()] ?? null
}

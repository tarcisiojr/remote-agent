import { readFileSync } from "node:fs"
import { resolve } from "node:path"
import { describe, expect, it } from "vitest"

import {
  contrastRatio,
  parseOklch,
  readCssVariables,
  WCAG_AA_TEXT,
  WCAG_AA_UI,
} from "./color"

// O Vitest roda a partir de web/ (ver vitest.config.ts).
const css = readFileSync(resolve(process.cwd(), "src/index.css"), "utf8")

/** Pares texto × fundo que precisam de contraste AA para texto (4,5:1). */
const TEXT_PAIRS: [string, string][] = [
  ["foreground", "background"],
  ["card-foreground", "card"],
  ["popover-foreground", "popover"],
  ["primary-foreground", "primary"],
  ["secondary-foreground", "secondary"],
  ["muted-foreground", "muted"],
  ["muted-foreground", "background"],
  ["muted-foreground", "sidebar"],
  ["muted-foreground", "sidebar-accent"],
  ["accent-foreground", "accent"],
  ["sidebar-foreground", "sidebar"],
  ["sidebar-accent-foreground", "sidebar-accent"],
  ["sidebar-primary-foreground", "sidebar-primary"],
  ["terminal-foreground", "terminal-background"],
  ["primary", "background"],
  ["destructive", "background"],
]

/** Elementos gráficos (ícones de status, foco) que precisam de 3:1. */
const UI_PAIRS: [string, string][] = [
  ["primary", "sidebar"],
  ["primary", "sidebar-accent"],
  ["ring", "background"],
  ["success", "background"],
  ["success", "sidebar"],
  ["success", "sidebar-accent"],
  ["warning", "background"],
  ["warning", "sidebar"],
  ["destructive", "sidebar"],
  ["terminal-cursor", "terminal-background"],
]

describe.each([":root", ".dark"])("tokens do tema em %s", (selector) => {
  const vars = readCssVariables(css, selector)

  const ratio = (fg: string, bg: string) => {
    const a = parseOklch(vars[fg] ?? "")
    const b = parseOklch(vars[bg] ?? "")
    if (!a || !b) {
      throw new Error(`token ausente ou fora do formato oklch: ${fg} / ${bg}`)
    }
    return contrastRatio(a, b)
  }

  it.each(TEXT_PAIRS)("%s sobre %s atinge 4,5:1", (fg, bg) => {
    expect(ratio(fg, bg)).toBeGreaterThanOrEqual(WCAG_AA_TEXT)
  })

  it.each(UI_PAIRS)("%s sobre %s atinge 3:1", (fg, bg) => {
    expect(ratio(fg, bg)).toBeGreaterThanOrEqual(WCAG_AA_UI)
  })
})

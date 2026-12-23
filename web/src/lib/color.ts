/**
 * Utilitários de cor: conversão OKLCH → sRGB e contraste WCAG 2.1.
 *
 * Usados para garantir que os tokens do tema (e, no futuro, os temas instalados
 * pela empresa) atendam ao contraste mínimo AA.
 *
 * @example
 * contrastRatio(parseOklch("oklch(0.2 0 0)")!, parseOklch("oklch(0.98 0 0)")!) // ≈ 15
 */

/** Cor em OKLCH: luminosidade (0–1), croma e matiz em graus. */
export interface Oklch {
  l: number
  c: number
  h: number
}

/** Componentes sRGB lineares, no intervalo 0–1. */
export interface LinearRgb {
  r: number
  g: number
  b: number
}

const OKLCH_PATTERN =
  /^oklch\(\s*([\d.]+)(%?)\s+([\d.]+)\s+([\d.]+)(?:deg)?\s*(?:\/\s*[\d.]+%?\s*)?\)$/i

/** AA para texto normal. */
export const WCAG_AA_TEXT = 4.5
/** AA para texto grande e componentes de interface (ícones, bordas de foco). */
export const WCAG_AA_UI = 3

/**
 * Interpreta uma string `oklch(L C H)`. Aceita L em fração ou porcentagem.
 * Devolve `null` quando o formato não é reconhecido.
 */
export function parseOklch(value: string): Oklch | null {
  const match = OKLCH_PATTERN.exec(value.trim())
  if (!match) {
    return null
  }
  const [, rawL, percent, rawC, rawH] = match
  const l = percent ? Number(rawL) / 100 : Number(rawL)
  return { l, c: Number(rawC), h: Number(rawH) }
}

/** Converte OKLCH para sRGB linear (fora da gama é recortado em 0–1). */
export function oklchToLinearRgb({ l, c, h }: Oklch): LinearRgb {
  const rad = (h * Math.PI) / 180
  const a = c * Math.cos(rad)
  const b = c * Math.sin(rad)

  const lp = (l + 0.3963377774 * a + 0.2158037573 * b) ** 3
  const mp = (l - 0.1055613458 * a - 0.0638541728 * b) ** 3
  const sp = (l - 0.0894841775 * a - 1.291485548 * b) ** 3

  return {
    r: clamp01(4.0767416621 * lp - 3.3077115913 * mp + 0.2309699292 * sp),
    g: clamp01(-1.2684380046 * lp + 2.6097574011 * mp - 0.3413193965 * sp),
    b: clamp01(-0.0041960863 * lp - 0.7034186147 * mp + 1.707614701 * sp),
  }
}

/** Luminância relativa WCAG a partir de sRGB linear. */
export function relativeLuminance({ r, g, b }: LinearRgb): number {
  return 0.2126 * r + 0.7152 * g + 0.0722 * b
}

/** Razão de contraste WCAG entre duas cores OKLCH (de 1 a 21). */
export function contrastRatio(fg: Oklch, bg: Oklch): number {
  const l1 = relativeLuminance(oklchToLinearRgb(fg))
  const l2 = relativeLuminance(oklchToLinearRgb(bg))
  const [hi, lo] = l1 > l2 ? [l1, l2] : [l2, l1]
  return (hi + 0.05) / (lo + 0.05)
}

/**
 * Lê as variáveis CSS (`--nome: valor;`) declaradas num bloco de seletor,
 * por exemplo `:root` ou `.dark`. Usado pelos testes de contraste dos tokens.
 */
export function readCssVariables(css: string, selector: string): Record<string, string> {
  const escaped = selector.replace(/[.*+?^${}()|[\]\\]/g, "\\$&")
  const block = new RegExp(`(?:^|\\n)${escaped}\\s*\\{([^}]*)\\}`).exec(css)
  if (!block) {
    return {}
  }
  const vars: Record<string, string> = {}
  for (const decl of block[1].matchAll(/--([\w-]+)\s*:\s*([^;]+);/g)) {
    vars[decl[1]] = decl[2].trim()
  }
  return vars
}

function clamp01(v: number): number {
  return Math.min(1, Math.max(0, v))
}

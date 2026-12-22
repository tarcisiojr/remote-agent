/** Letras que o cabeçalho garante no começo e no trecho final de um título cortado. */
const HEAD = 6
const TAIL = 5

export interface TitleCut {
  /** Começo, que encolhe com reticências. */
  head: string
  /** Trecho que nunca encolhe. */
  tail: string
  /** O que vem depois do trecho; é o primeiro a encolher. */
  rest: string
}

/**
 * Divide o título para o corte cair no meio: "issue-12-corrigir-login" e
 * "issue-12-corrigir-senha" não podem virar o mesmo "issue-12-corr…". O trecho
 * que fica é o fim ou, se outra sessão termina igual, um que só este título tem.
 */
export function cutTitle(title: string, others: string[]): TitleCut {
  const chars = [...title]
  if (chars.length <= HEAD + TAIL + 1) {
    return { head: title, tail: "", rest: "" }
  }
  const start = chars.slice(0, HEAD).join("")
  // Só confunde quem começa igual; o que muda no começo já aparece.
  const alike = others.filter((o) => o !== title && o.startsWith(start)).map((o) => o.slice(start.length))
  const end = chars.length - TAIL
  const at = (i: number): TitleCut => ({
    head: chars.slice(0, i).join(""),
    tail: chars.slice(i, i + TAIL).join(""),
    rest: chars.slice(i + TAIL).join(""),
  })
  const last = at(end)
  if (!alike.some((o) => o.endsWith(last.tail))) {
    return last
  }
  for (let i = HEAD; i < end; i++) {
    const cut = at(i)
    if (!alike.some((o) => o.includes(cut.tail))) {
      return cut
    }
  }
  return last
}

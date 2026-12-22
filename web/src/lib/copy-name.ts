/** Tira a marca de cópia do fim, para a cópia da cópia não virar "Nome (cópia) (cópia)". */
const MARK = / \(cópia(?: \d+)?\)$/
const SLUG_MARK = /-copia(?:-\d+)?$/

/**
 * O nome sugerido para a cópia: "Nome (cópia)", ou "Nome (cópia 2)" se já houver.
 * O nome encurta para a marca caber em `max`.
 */
export function copyName(name: string, taken: string[], max: number): string {
  const used = new Set(taken.map((t) => t.toLowerCase()))
  return firstFree(used, (n) => {
    const mark = n === 1 ? " (cópia)" : ` (cópia ${n})`
    return cut(name.replace(MARK, ""), max - mark.length).trimEnd() + mark
  })
}

/** O mesmo para um identificador: "nome-copia", depois "nome-copia-2". */
export function copySlug(slug: string, taken: string[], max: number): string {
  return firstFree(new Set(taken), (n) => {
    const mark = n === 1 ? "-copia" : `-copia-${n}`
    return (
      slug
        .replace(SLUG_MARK, "")
        .slice(0, max - mark.length)
        .replace(/-+$/, "") + mark
    )
  })
}

function firstFree(used: Set<string>, candidate: (n: number) => string): string {
  for (let n = 1; ; n++) {
    const name = candidate(n)
    if (!used.has(name.toLowerCase())) return name
  }
}

/** Corta por caractere, sem partir um emoji ao meio. */
const cut = (text: string, max: number) => [...text].slice(0, max).join("")

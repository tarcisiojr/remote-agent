/** Linha de uma comparação entre dois textos. */
export interface DiffLine {
  kind: "same" | "added" | "removed"
  text: string
}

const splitLines = (text: string) => (text === "" ? [] : text.replace(/\n$/, "").split("\n"))

/** Compara dois textos linha a linha (maior subsequência comum). */
export function diffLines(before: string, after: string): DiffLine[] {
  const a = splitLines(before)
  const b = splitLines(after)
  // common[i][j] = linhas em comum entre a[i..] e b[j..].
  const common = Array.from({ length: a.length + 1 }, () => new Array<number>(b.length + 1).fill(0))
  for (let i = a.length - 1; i >= 0; i--) {
    for (let j = b.length - 1; j >= 0; j--) {
      common[i][j] = a[i] === b[j] ? common[i + 1][j + 1] + 1 : Math.max(common[i + 1][j], common[i][j + 1])
    }
  }
  const out: DiffLine[] = []
  let i = 0
  let j = 0
  while (i < a.length || j < b.length) {
    if (i < a.length && j < b.length && a[i] === b[j]) {
      out.push({ kind: "same", text: a[i++] })
      j++
    } else if (i < a.length && (j === b.length || common[i + 1][j] >= common[i][j + 1])) {
      out.push({ kind: "removed", text: a[i++] })
    } else {
      out.push({ kind: "added", text: b[j++] })
    }
  }
  return out
}

/** Dockerfile inicial: pacotes de sistema sobre a imagem base da plataforma. */
export function dockerfileTemplate(baseImage: string): string {
  return `FROM ${baseImage}

USER root
RUN apt-get update \\
 && apt-get install -y --no-install-recommends jq \\
 && rm -rf /var/lib/apt/lists/*

USER dev
`
}

/**
 * Troca a imagem pronta do devcontainer.json pelo Dockerfile (ou o contrário).
 * Devolve null se o texto tiver comentários ou erros: reescrevê-lo perderia
 * algo que a pessoa escreveu.
 */
export function toggleBuild(devcontainer: string, build: boolean): string | null {
  let file: unknown
  try {
    file = JSON.parse(devcontainer)
  } catch {
    return null
  }
  if (typeof file !== "object" || file === null || Array.isArray(file)) {
    return null
  }
  const { name, ...rest } = file as Record<string, unknown>
  delete rest.build
  if (build) {
    delete rest.image
  }
  const source = build ? { build: { dockerfile: "Dockerfile" } } : {}
  return JSON.stringify({ name, ...source, ...rest }, null, 2) + "\n"
}

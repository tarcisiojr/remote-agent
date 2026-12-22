/** Trecho dentro de uma linha. */
export type Inline =
  { kind: "text" | "code" | "strong" | "em"; text: string } | { kind: "link"; text: string; href: string }

export type Block =
  | { kind: "heading"; level: number; content: Inline[] }
  | { kind: "paragraph" | "quote"; content: Inline[] }
  | { kind: "list"; ordered: boolean; items: { depth: number; content: Inline[] }[] }
  | { kind: "code"; info: string; text: string }
  | { kind: "rule" }

const INLINE = /`([^`]+)`|\*\*([^*]+)\*\*|\*([^*\s][^*]*)\*|(!?)\[([^\]]*)\]\(([^)\s]+)\)/g

/**
 * Os trechos de uma linha. Imagem e endereço que não é http(s) ficam como foram
 * escritos: a tela não busca nada de fora por causa de um texto de outra pessoa.
 */
export function parseInline(text: string): Inline[] {
  const out: Inline[] = []
  let last = 0
  for (const m of text.matchAll(INLINE)) {
    const [whole, code, strong, em, image, label, href] = m
    let node: Inline | null = null
    if (code !== undefined) node = { kind: "code", text: code }
    else if (strong !== undefined) node = { kind: "strong", text: strong }
    else if (em !== undefined) node = { kind: "em", text: em }
    else if (!image && /^https?:\/\//i.test(href)) node = { kind: "link", text: label || href, href }
    if (!node) continue
    if (m.index > last) out.push({ kind: "text", text: text.slice(last, m.index) })
    out.push(node)
    last = m.index + whole.length
  }
  if (last < text.length) out.push({ kind: "text", text: text.slice(last) })
  return out
}

const HEADING = /^(#{1,6})\s+(.*)$/
const ITEM = /^(\s*)(?:[-*+]|(\d+)[.)])\s+(.*)$/
const RULE = /^\s*([-*_])(\s*\1){2,}\s*$/
const FENCE = /^\s*(`{3,}|~{3,})(.*)$/

/** Fecha o bloco a linha que só tem a marca, com o tamanho da que abriu ou maior. */
const closes = (line: string, mark: string) => line.trim().startsWith(mark) && /^(`+|~+)$/.test(line.trim())

/**
 * Markdown em blocos, para pré-visualizar instruções. HTML não é interpretado:
 * aparece como texto, inclusive um comentário que só o agente leria. Pelo mesmo
 * motivo, o que está ao lado da marca de um bloco de código não some.
 */
export function parseMarkdown(source: string): Block[] {
  const lines = source.replace(/\r\n?/g, "\n").split("\n")
  const blocks: Block[] = []
  let paragraph: string[] = []
  const flush = () => {
    if (paragraph.length > 0) blocks.push({ kind: "paragraph", content: parseInline(paragraph.join(" ")) })
    paragraph = []
  }
  for (let i = 0; i < lines.length; i++) {
    const line = lines[i]
    const fence = FENCE.exec(line)
    if (fence) {
      flush()
      const body: string[] = []
      for (i++; i < lines.length && !closes(lines[i], fence[1]); i++) body.push(lines[i])
      blocks.push({ kind: "code", info: fence[2].trim(), text: body.join("\n") })
      continue
    }
    const heading = HEADING.exec(line)
    const item = ITEM.exec(line)
    const previous = blocks.at(-1)
    if (line.trim() === "") {
      flush()
    } else if (heading) {
      flush()
      blocks.push({ kind: "heading", level: heading[1].length, content: parseInline(heading[2]) })
    } else if (RULE.test(line)) {
      flush()
      blocks.push({ kind: "rule" })
    } else if (item) {
      flush()
      const entry = { depth: Math.min(Math.floor(item[1].length / 2), 3), content: parseInline(item[3]) }
      const ordered = item[2] !== undefined
      if (previous?.kind === "list" && (previous.ordered === ordered || entry.depth > 0)) previous.items.push(entry)
      else blocks.push({ kind: "list", ordered, items: [entry] })
    } else if (line.startsWith(">")) {
      flush()
      blocks.push({ kind: "quote", content: parseInline(line.replace(/^>\s?/, "")) })
    } else if (paragraph.length === 0 && /^\s+/.test(line) && previous?.kind === "list" && lines[i - 1].trim() !== "") {
      // Continuação do item de cima.
      previous.items.at(-1)!.content.push({ kind: "text", text: " " }, ...parseInline(line.trim()))
    } else {
      paragraph.push(line.trim())
    }
  }
  flush()
  return blocks
}

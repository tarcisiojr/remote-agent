import type { EventSource, Playbook, PlaybookChoice, PlaybookField, ProfileItem, UsablePlaybook } from "./api"

/** O começo de um playbook novo: mostra um campo de cada tipo. */
export const BLANK_PLAYBOOK: Playbook = { name: "", description: "", text: "", fields: [] }

const PLACEHOLDER = /\{\{[ \t]*([^{}\n]*?)[ \t]*\}\}/g
const KEY = /^[a-z][a-z0-9_]{0,39}$/

/** Os campos citados no texto, na ordem em que aparecem. */
export function citedKeys(text: string): string[] {
  return [...new Set([...text.matchAll(PLACEHOLDER)].map((m) => m[1]))]
}

/** Os nomes que o servidor recusaria. */
export const badKeys = (text: string) => citedKeys(text).filter((key) => !KEY.test(key))

/** Os campos do texto, com o que já se sabe de cada um. Um que saiu do texto fica de fora. */
export function fieldsOf(text: string, known: PlaybookField[]): PlaybookField[] {
  return citedKeys(text)
    .filter((key) => KEY.test(key))
    .map((key) => known.find((f) => f.key === key) ?? { key, label: "", type: "text", required: true, initial: "" })
}

export const initialValues = (p: Playbook, from: Record<string, string> = {}): Record<string, string> =>
  Object.fromEntries(p.fields.map((f) => [f.key, accepted(f, from[f.key]) ?? f.initial ?? ""]))

/** O valor de antes, se o campo ainda o aceita. */
const accepted = (f: PlaybookField, value?: string) =>
  value !== undefined && (f.type === "text" || f.options?.includes(value)) ? value : undefined

/** O que ainda falta preencher. */
export const missingFields = (
  p: Playbook,
  values: Record<string, string>,
  event: Record<string, EventSource> = {}
): PlaybookField[] => p.fields.filter((f) => f.required && !event[f.key] && !values[f.key]?.trim())

export const EVENT_SOURCES: Record<EventSource, string> = {
  title: "título do evento",
  body: "texto do evento",
  url: "endereço do evento",
}

/** Prévia das instruções de um gatilho. O texto que vale é o que o servidor monta. */
export function fillPlaybook(
  p: Playbook,
  values: Record<string, string>,
  event: Record<string, EventSource> = {}
): string {
  const label = (key: string) => p.fields.find((f) => f.key === key)?.label || key
  return p.text.replace(PLACEHOLDER, (_, key: string) =>
    event[key] ? `[${label(key)}: ${EVENT_SOURCES[event[key]]}]` : (values[key] ?? "").trim()
  )
}

/** Um playbook inteiro em texto, para ler e comparar versões. */
export function playbookText(p: Playbook): string {
  const fields = p.fields.map((f) => {
    const parts = [
      f.type === "choice" ? `escolha entre ${f.options?.join(", ")}` : "texto",
      f.required ? "obrigatório" : "opcional",
      ...(f.initial ? [`começa com "${f.initial}"`] : []),
    ]
    return `- {{${f.key}}} ${f.label}: ${parts.join("; ")}`
  })
  return [p.text, ...(fields.length > 0 ? [`\nCampos:\n${fields.join("\n")}`] : [])].join("\n")
}

export interface DiffLine {
  mark: "+" | "-" | " "
  text: string
}

/** O que muda de um texto para o outro, linha a linha. */
export function diffLines(before: string, after: string): DiffLine[] {
  const [a, b] = [before.split("\n"), after.split("\n")]
  // common[i][j] é quantas linhas a[i..] e b[j..] têm em comum, na mesma ordem.
  const common = Array.from({ length: a.length + 1 }, () => new Array<number>(b.length + 1).fill(0))
  for (let i = a.length - 1; i >= 0; i--) {
    for (let j = b.length - 1; j >= 0; j--) {
      common[i][j] = a[i] === b[j] ? common[i + 1][j + 1] + 1 : Math.max(common[i + 1][j], common[i][j + 1])
    }
  }
  const out: DiffLine[] = []
  let [i, j] = [0, 0]
  while (i < a.length || j < b.length) {
    if (i < a.length && j < b.length && a[i] === b[j]) {
      out.push({ mark: " ", text: a[i] })
      i++
      j++
    } else if (i < a.length && (j === b.length || common[i + 1][j] >= common[i][j + 1])) {
      out.push({ mark: "-", text: a[i++] })
    } else {
      out.push({ mark: "+", text: b[j++] })
    }
  }
  return out
}

/** Os que dá para usar no time: os de outros times ficam de fora. */
export const playbooksFor = (list: UsablePlaybook[], teamId: string) =>
  list.filter((p) => p.level !== "team" || p.teamId === teamId)

export const usesLabel = ({ uses = 0 }: Pick<ProfileItem, "uses">) =>
  uses === 0 ? "ainda não usado" : uses === 1 ? "usado 1 vez" : `usado ${uses.toLocaleString("pt-BR")} vezes`

/** O que o agente de um gatilho ou agendamento faz: um playbook ou um texto solto. */
export interface Work {
  instructions: string
  playbook?: PlaybookChoice
}

/** Falta escrever as instruções obrigatórias ou preencher um campo. */
export function incomplete(work: Work, content: Playbook | undefined, required: boolean): boolean {
  if (!work.playbook) return required && !work.instructions.trim()
  return !!content && missingFields(content, work.playbook.values, work.playbook.event).length > 0
}

/** O que vai no pedido: o playbook ou as instruções, nunca os dois. */
export const workRequest = ({ instructions, playbook }: Work) => (playbook ? { playbook } : { instructions })

/** O que está gravado, para editar. O texto que saiu do playbook não vira instrução solta. */
export function workOf({
  instructions,
  playbook: p,
}: {
  instructions: string
  playbook?: PlaybookChoice | null
}): Work {
  if (!p) return { instructions }
  return {
    instructions: "",
    playbook: { id: p.id, version: p.version, values: { ...p.values }, event: { ...p.event } },
  }
}

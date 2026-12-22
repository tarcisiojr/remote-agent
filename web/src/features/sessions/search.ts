import { sessionsByActivity, type SandboxView, type SessionView } from "./model"

/**
 * Busca e filtros sobre a lista já carregada. Tudo aqui é função pura: se a
 * lista passar a ser paginada, basta trocar `filterSandboxes` e `searchEntries`
 * por consultas à API.
 */

export type StateFilter = "waiting" | "running" | "suspended"

export interface Criteria {
  text: string
  state: StateFilter | null
  /** Só as sandboxes desta pessoa. */
  ownerId?: string
}

export const NO_CRITERIA: Criteria = { text: "", state: null }

export function hasCriteria(c: Criteria): boolean {
  return searchWords(c.text).length > 0 || c.state !== null || c.ownerId !== undefined
}

type FieldKind = "title" | "subject" | "name" | "repo" | "branch" | "owner" | "id" | "output"

interface Field {
  kind: FieldKind
  text: string
}

/** Quanto vale achar uma palavra em cada campo: o que a pessoa escreveu pesa mais que a saída. */
const WEIGHT: Record<FieldKind, number> = {
  title: 20,
  subject: 20,
  name: 16,
  repo: 12,
  branch: 10,
  owner: 8,
  id: 8,
  output: 2,
}

const FIELD_LABEL: Record<FieldKind, string> = {
  title: "título",
  subject: "assunto",
  name: "sessão",
  repo: "repositório",
  branch: "branch",
  owner: "dono",
  id: "id",
  output: "saída",
}

/** Por que um item apareceu, quando o que casou não está no nome exibido. */
export interface Reason {
  label: string
  text: string
}

// ---------------------------------------------------------------- texto

/** Sem acento e em minúsculas. */
export function fold(text: string): string {
  const lower = text.toLowerCase()
  // A saída do terminal é quase toda ASCII: normalizar só o resto deixa a busca leve.
  return /[^\0-\x7f]/.test(lower) ? lower.normalize("NFD").replace(/\p{M}/gu, "") : lower
}

/** Endereço do repositório sem o que não identifica: protocolo e ".git". */
function bareRepo(url: string): string {
  return url.replace(/^\w+:\/\//, "").replace(/\.git\/?$/, "")
}

/** Palavras procuradas. Um endereço colado inteiro também encontra o repositório. */
export function searchWords(text: string): string[] {
  return [...new Set(fold(text).split(/\s+/).map(bareRepo).filter(Boolean))]
}

export interface TextPart {
  text: string
  match: boolean
}

/** Separa os trechos do texto original que casam com alguma palavra. */
export function highlightParts(text: string, words: string[]): TextPart[] {
  // Posição de cada caractere sem acento no texto original.
  let folded = ""
  const origin: number[] = []
  let at = 0
  for (const char of text) {
    const f = fold(char)
    for (let i = 0; i < f.length; i++) {
      origin.push(at)
    }
    folded += f
    at += char.length
  }
  origin.push(text.length)

  const ranges: Array<[number, number]> = []
  for (const word of words) {
    for (let i = folded.indexOf(word); i !== -1; i = folded.indexOf(word, i + word.length)) {
      ranges.push([origin[i], origin[i + word.length]])
    }
  }
  ranges.sort((a, b) => a[0] - b[0])

  const parts: TextPart[] = []
  let end = 0
  for (const [from, to] of ranges) {
    if (to <= end) {
      continue
    }
    const start = Math.max(from, end)
    if (start > end) {
      parts.push({ text: text.slice(end, start), match: false })
    }
    parts.push({ text: text.slice(start, to), match: true })
    end = to
  }
  if (end < text.length) {
    parts.push({ text: text.slice(end), match: false })
  }
  return parts
}

/** Corta o começo de um texto longo, para o trecho que casou caber na linha. */
export function excerpt(text: string, words: string[], lead: number): string {
  const [first] = highlightParts(text, words)
  // Cortar menos de três letras não abre espaço: o "…" ocupa o lugar delas.
  if (!first || first.match || first.text.length === text.length || first.text.length < lead + 3) {
    return text
  }
  return "…" + text.slice(first.text.length - lead)
}

// ---------------------------------------------------------------- casamento

function sandboxFields(s: SandboxView): Field[] {
  return [
    { kind: "title", text: s.title },
    { kind: "repo", text: bareRepo(s.repoUrl ?? "") },
    { kind: "branch", text: s.branch ?? "" },
    { kind: "owner", text: s.ownerName ?? "" },
    { kind: "id", text: s.id },
  ]
}

function sessionFields(s: SessionView): Field[] {
  return [
    { kind: "subject", text: s.label === s.name ? "" : s.label },
    { kind: "name", text: s.name },
    // A linha mais recente primeiro: é ela que explica melhor o resultado.
    ...s.preview.map((text): Field => ({ kind: "output", text })).reverse(),
  ]
}

interface Hit {
  word: string
  field: Field
  score: number
}

type FoldedField = Field & { folded: string }

const foldFields = (fields: Field[]): FoldedField[] => fields.map((f) => ({ ...f, folded: fold(f.text) }))

/** O melhor campo para cada palavra; null se alguma não aparece em nenhum. */
function matchAll(fields: FoldedField[], words: string[]): Hit[] | null {
  const hits: Hit[] = []
  for (const word of words) {
    let best: Hit | null = null
    for (const field of fields) {
      const at = field.folded.indexOf(word)
      if (at === -1) {
        continue
      }
      // Começo de palavra vale um pouco mais que o meio dela.
      const boundary = at === 0 || /[^\p{L}\p{N}]/u.test(field.folded[at - 1])
      const score = WEIGHT[field.kind] + (boundary ? 1 : 0)
      if (!best || score > best.score) {
        best = { word, field, score }
      }
    }
    if (!best) {
      return null
    }
    hits.push(best)
  }
  return hits
}

const isSessionField = (f: Field) => f.kind === "subject" || f.kind === "name" || f.kind === "output"

/** O primeiro casamento que os nomes já exibidos não mostram. */
function reasonFor(hits: Hit[], shown: string[]): Reason | undefined {
  const visible = shown.map(fold)
  const hidden = hits.find((h) => !visible.some((v) => v.includes(h.word)))
  return hidden && { label: FIELD_LABEL[hidden.field.kind], text: hidden.field.text }
}

function sandboxAllowed(s: SandboxView, c: Criteria): boolean {
  if (c.ownerId !== undefined && s.ownerId !== undefined && s.ownerId !== c.ownerId) {
    return false
  }
  switch (c.state) {
    case "waiting":
      return s.sessions.some(isWaiting)
    case "running":
      return s.state === "running"
    case "suspended":
      return s.state === "suspended" || s.state === "suspending"
    case null:
      return true
  }
}

const isWaiting = (s: SessionView) => s.alert?.waiting === true

/** Sessões que esperam a pessoa, em todas as sandboxes: o filtro não muda este número. */
export function waitingCount(sandboxes: SandboxView[]): number {
  return sandboxes.reduce((n, s) => n + s.sessions.filter(isWaiting).length, 0)
}

// ---------------------------------------------------------------- barra lateral

/** Sandbox filtrada, só com as sessões que interessam. */
export interface SandboxMatch {
  sandbox: SandboxView
  sessions: SessionView[]
  reason?: Reason
  /** Motivo de cada sessão, pela chave dela. */
  sessionReasons: Record<string, Reason | undefined>
}

/**
 * Filtra a lista sem mudar a ordem. A sandbox que casa sozinha traz todas as
 * sessões; as outras, só as sessões que casam.
 */
export function filterSandboxes(sandboxes: SandboxView[], criteria: Criteria): SandboxMatch[] {
  const words = searchWords(criteria.text)
  return sandboxes.flatMap((sandbox): SandboxMatch[] => {
    if (!sandboxAllowed(sandbox, criteria)) {
      return []
    }
    const sessions = criteria.state === "waiting" ? sandbox.sessions.filter(isWaiting) : sandbox.sessions
    const own = foldFields(sandboxFields(sandbox))
    const ownHits = matchAll(own, words)
    if (ownHits) {
      return [{ sandbox, sessions, reason: reasonFor(ownHits, [sandbox.label]), sessionReasons: {} }]
    }
    const found = sessions.flatMap((session) => {
      const hits = matchAll([...foldFields(sessionFields(session)), ...own], words)
      return hits ? [{ session, hits }] : []
    })
    if (found.length === 0) {
      return []
    }
    return [
      {
        sandbox,
        sessions: found.map((f) => f.session),
        reason: reasonFor(
          found[0].hits.filter((h) => !isSessionField(h.field)),
          [sandbox.label]
        ),
        sessionReasons: Object.fromEntries(
          found.map(({ session, hits }) => [
            session.key,
            reasonFor(
              hits.filter((h) => isSessionField(h.field)),
              [session.label]
            ),
          ])
        ),
      },
    ]
  })
}

/** Quantos resultados há, para a tela e para o leitor de tela. */
export function resultSummary(matches: SandboxMatch[]): string {
  if (matches.length === 0) {
    return "Nenhum resultado"
  }
  const sessions = matches.reduce((n, m) => n + m.sessions.length, 0)
  const groups = plural(matches.length, "sandbox", "sandboxes")
  return sessions === 0 ? groups : `${plural(sessions, "sessão", "sessões")} em ${groups}`
}

export function plural(n: number, one: string, many: string): string {
  return `${n} ${n === 1 ? one : many}`
}

// ---------------------------------------------------------------- paleta "Ir para"

/** Destino da paleta: uma sessão, ou a sandbox que não tem nenhuma. */
export interface Entry {
  key: string
  sandbox: SandboxView
  session?: SessionView
  reason?: Reason
}

/**
 * Destinos que casam, do mais relevante ao menos. No empate (e sem texto),
 * vale a ordem da visão geral: quem espera a pessoa, depois a atividade.
 */
export function searchEntries(sandboxes: SandboxView[], text: string): Entry[] {
  const words = searchWords(text)
  const byId = new Map(
    sandboxes.map((sandbox) => [sandbox.id, { sandbox, fields: foldFields(sandboxFields(sandbox)) }])
  )
  const targets = [
    ...sessionsByActivity(sandboxes).map((session) => ({ id: session.sandboxId, session })),
    ...sandboxes.filter((s) => s.sessions.length === 0).map((s) => ({ id: s.id, session: undefined })),
  ]
  return targets
    .flatMap(({ id, session }) => {
      const { sandbox, fields } = byId.get(id)!
      const hits = matchAll(session ? [...foldFields(sessionFields(session)), ...fields] : fields, words)
      if (!hits) {
        return []
      }
      const shown = session ? [session.label, sandbox.label] : [sandbox.label]
      const entry: Entry = { key: session?.key ?? sandbox.id, sandbox, session, reason: reasonFor(hits, shown) }
      return [{ entry, score: hits.reduce((n, h) => n + h.score, 0) }]
    })
    .sort((a, b) => b.score - a.score)
    .map((r) => r.entry)
}

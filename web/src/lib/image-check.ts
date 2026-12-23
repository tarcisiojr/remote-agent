import type { ImageCheck, ImageFinding, SeverityCounts } from "./api/types"

/** Um dia, sem a hora: "22/12/2026". */
export const day = (at: string) => new Date(at).toLocaleDateString("pt-BR")

/** Um tamanho aproximado: "18 GB", "1,4 GB", "300 MB". */
export const sizeText = (bytes: number) =>
  bytes >= 1e9
    ? `${(bytes / 1e9).toLocaleString("pt-BR", { maximumFractionDigits: bytes < 1e10 ? 1 : 0 })} GB`
    : `${Math.max(1, Math.round(bytes / 1e6))} MB`

const NAMES = [
  ["critical", "crítica", "críticas"],
  ["high", "alta", "altas"],
  ["medium", "média", "médias"],
  ["low", "baixa", "baixas"],
] as const

const SEVERITY: Record<string, string> = { CRITICAL: "Crítica", HIGH: "Alta", MEDIUM: "Média", LOW: "Baixa" }
export const severityName = (severity: string) => SEVERITY[severity] ?? "Sem classificação"

/** "2 críticas, 5 altas"; vazio, sem nenhuma. */
export function countsText(counts: SeverityCounts): string {
  return NAMES.filter(([key]) => counts[key] > 0)
    .map(([key, one, many]) => `${counts[key]} ${counts[key] === 1 ? one : many}`)
    .join(", ")
}

/** Quantas falhas a imagem tem ao todo, de onde quer que venham. */
export const totalOf = (check: ImageCheck) =>
  [check.own, check.base, check.excepted].reduce((n, c) => n + c.critical + c.high + c.medium + c.low, 0)

export interface CheckSummary {
  tone: "blocked" | "warning" | "unknown" | "waiting" | "clear"
  text: string
  /** De quando é o resultado. */
  when?: string
}

/**
 * O resultado em uma linha. Nunca diz que a imagem é segura: só o que a verificação
 * achou, e de quando ela é.
 */
export function summarize(check: ImageCheck): CheckSummary {
  const when =
    check.scannedAt && check.dbAt
      ? `Conferida em ${day(check.scannedAt)}, com a base de ${day(check.dbAt)}.`
      : undefined
  const own = countsText(check.own)
  if (check.signatureError) {
    return { tone: "blocked", text: `A assinatura não confere: ${check.signatureError}`, when }
  }
  if (check.blockedReason) {
    const flaws = check.blocking === 1 ? "1 falha" : `${check.blocking} falhas`
    const text =
      check.blocking > 0
        ? `Impedida por ${flaws}. Ao todo, ${own}`
        : `Impedida por não estar verificada: ${check.reason ?? "sem resultado"}`
    return { tone: "blocked", text, when }
  }
  if (check.status === "pending") {
    return { tone: "waiting", text: "Ainda não verificada" }
  }
  if (check.status === "unverified") {
    return { tone: "unknown", text: `Não verificada: ${check.reason ?? "sem resultado"}`, when }
  }
  if (check.blocksAt) {
    return { tone: "warning", text: `${own}. Passa a impedir em ${day(check.blocksAt)}`, when }
  }
  if (own) {
    return { tone: "warning", text: `${own}. Nenhuma impede`, when }
  }
  return { tone: "clear", text: "Nenhuma falha a impedir", when }
}

/** Onde ler sobre a falha; ausente, para um código que não se conhece. */
export function findingLink({ id }: Pick<ImageFinding, "id">): string | undefined {
  if (/^CVE-\d{4}-\d+$/.test(id)) return `https://nvd.nist.gov/vuln/detail/${id}`
  if (/^GHSA(-[a-z0-9]{4}){3}$/.test(id)) return `https://github.com/advisories/${id}`
  return undefined
}

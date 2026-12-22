import type { Rules } from "../security"
import type { ImageCheck, ImageException, ImageFinding, SeverityCounts } from "./types"

const DAY = 86_400_000
const DIGEST = "sha256:4f1c0de5b2a94d7f8e6b3c1a09d7e5f2b8c6a4d3e1f0997788665544332211aa"

type Flaw = Pick<ImageFinding, "id" | "package" | "version" | "fixed" | "severity">

/** O que já vem na imagem da plataforma da demonstração. */
const BASE: Flaw[] = [
  { id: "CVE-2099-1101", package: "libtiff6", version: "4.5.0-6", severity: "HIGH" },
  { id: "CVE-2099-1102", package: "perl-base", version: "5.36.0-7", severity: "MEDIUM" },
  { id: "CVE-2099-1103", package: "libsystemd0", version: "252.30-1", severity: "LOW" },
]

/** O que um Dockerfile da demonstração traz: as falhas aparecem com o pacote antigo. */
function flawsOf(dockerfile: string): Flaw[] {
  const flaws: Flaw[] = []
  if (/lodash@4\.17\.4\b/.test(dockerfile)) {
    flaws.push(
      { id: "CVE-2099-0002", package: "lodash", version: "4.17.4", fixed: "4.17.12", severity: "CRITICAL" },
      { id: "CVE-2099-0011", package: "lodash", version: "4.17.4", fixed: "4.17.21", severity: "HIGH" }
    )
  }
  if (dockerfile !== "") {
    flaws.push({ id: "CVE-2099-0021", package: "imagemagick", version: "8:6.9.11", severity: "HIGH" })
  }
  return flaws
}

const LEVEL = { never: 0, critical: 1, high: 2, medium: 3 }
const RANK: Record<string, number> = { CRITICAL: 1, HIGH: 2, MEDIUM: 3 }

function count(list: Flaw[]): SeverityCounts {
  const of = (severity: string) => list.filter((f) => f.severity === severity).length
  return {
    critical: of("CRITICAL"),
    high: of("HIGH"),
    medium: of("MEDIUM"),
    low: of("LOW"),
    fixable: list.filter((f) => f.fixed).length,
  }
}

const activeAt = (e: ImageException, now: number) => !e.revokedAt && Date.parse(e.expiresAt) > now

/** As falhas de uma imagem, julgadas pelas regras e exceções de agora. */
export function demoFindings(
  blueprintId: string,
  dockerfile: string,
  rules: Rules["blueprints"],
  exceptions: ImageException[],
  now: number
): ImageFinding[] {
  const excepted = (f: Flaw) =>
    exceptions.some(
      (e) =>
        activeAt(e, now) &&
        e.vulnId === f.id &&
        e.package === f.package &&
        (e.scope === "organization" || e.targetId === blueprintId)
    )
  const key = (f: Flaw) => `${f.id}|${f.package}|${f.version}`
  const own = flawsOf(dockerfile).map((f): ImageFinding => {
    const group = excepted(f) ? "excepted" : "own"
    const counts = (RANK[f.severity] ?? 9) <= LEVEL[rules.blockFrom.value] && (!!f.fixed || rules.unfixed.value)
    return { ...f, key: key(f), group, blocking: group === "own" && counts }
  })
  return [...own, ...BASE.map((f): ImageFinding => ({ ...f, key: key(f), group: "base", blocking: false }))]
}

/** O resumo que acompanha uma versão. */
export function demoCheck(findings: ImageFinding[], platform: boolean, now: number): ImageCheck {
  const of = (group: ImageFinding["group"]) => count(findings.filter((f) => f.group === group))
  const blocking = findings.filter((f) => f.blocking).length
  return {
    ...(platform ? { platform } : { digest: DIGEST, signedAt: new Date(now - DAY).toISOString() }),
    status: "scanned",
    dbAt: new Date(now - DAY).toISOString(),
    scannedAt: new Date(now).toISOString(),
    own: of("own"),
    base: of("base"),
    excepted: of("excepted"),
    blocking,
    ...(blocking > 0 && {
      blockedReason: `A imagem deste blueprint foi impedida: ${blocking === 1 ? "1 falha" : `${blocking} falhas`} com correção. Construa-a de novo com a correção ou peça uma exceção a quem administra a plataforma.`,
    }),
  }
}

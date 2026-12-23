import { expect, it } from "vitest"

import type { ImageCheck } from "./api"
import { countsText, day, findingLink, severityName, sizeText, summarize, totalOf } from "./image-check"

const none = { critical: 0, high: 0, medium: 0, low: 0, fixable: 0 }
const check = (p: Partial<ImageCheck> = {}): ImageCheck => ({
  status: "scanned",
  own: none,
  base: none,
  excepted: none,
  blocking: 0,
  scannedAt: "2026-12-12T12:00:00Z",
  dbAt: "2026-12-11T12:00:00Z",
  ...p,
})

it("conta as falhas por gravidade, no singular e no plural", () => {
  expect(countsText({ ...none, critical: 1, high: 5, low: 1 })).toBe("1 crítica, 5 altas, 1 baixa")
  expect(countsText(none)).toBe("")
  expect(totalOf(check({ own: { ...none, high: 2 }, base: { ...none, low: 3 } }))).toBe(5)
  expect(severityName("CRITICAL")).toBe("Crítica")
  expect(severityName("UNKNOWN")).toBe("Sem classificação")
})

it("diz o que a verificação achou, e de quando ela é", () => {
  const own = { ...none, critical: 2, high: 1 }
  expect(summarize(check())).toEqual({
    tone: "clear",
    text: "Nenhuma falha a impedir",
    when: "Conferida em 12/12/2026, com a base de 11/12/2026.",
  })
  expect(summarize(check({ own }))).toMatchObject({ tone: "warning", text: "2 críticas, 1 alta. Nenhuma impede" })
  expect(summarize(check({ own, blocking: 2, blockedReason: "x" }))).toMatchObject({
    tone: "blocked",
    text: "Impedida por 2 falhas. Ao todo, 2 críticas, 1 alta",
  })
  const blocksAt = "2026-12-19T12:00:00Z"
  expect(summarize(check({ own, blocksAt }))).toMatchObject({
    tone: "warning",
    text: `2 críticas, 1 alta. Passa a impedir em ${day(blocksAt)}`,
  })
})

it("sem resultado, nunca parece estar tudo bem", () => {
  const blank = { scannedAt: undefined, dbAt: undefined }
  expect(summarize(check({ ...blank, status: "pending" }))).toEqual({ tone: "waiting", text: "Ainda não verificada" })
  expect(summarize(check({ ...blank, status: "unverified", reason: "sem a base de falhas" }))).toMatchObject({
    tone: "unknown",
    text: "Não verificada: sem a base de falhas",
  })
  expect(summarize(check({ ...blank, status: "unverified" })).text).toBe("Não verificada: sem resultado")
  expect(summarize(check({ ...blank, status: "unverified", blockedReason: "x" }))).toMatchObject({
    tone: "blocked",
    text: "Impedida por não estar verificada: sem resultado",
  })
  // A assinatura recusada vale mais do que o resultado.
  expect(summarize(check({ signatureError: "o conteúdo mudou", blockedReason: "x" }))).toMatchObject({
    tone: "blocked",
    text: "A assinatura não confere: o conteúdo mudou",
  })
})

it("só cria link para os códigos que conhece", () => {
  expect(findingLink({ id: "CVE-2099-0002" })).toBe("https://nvd.nist.gov/vuln/detail/CVE-2099-0002")
  expect(findingLink({ id: "GHSA-jf85-cpcp-j695" })).toBe("https://github.com/advisories/GHSA-jf85-cpcp-j695")
  expect(findingLink({ id: "CVE-1/../../x" })).toBeUndefined()
  expect(findingLink({ id: "TEMP-0841856" })).toBeUndefined()
})

it("mostra tamanhos como se lê", () => {
  expect([18.4e9, 1.44e9, 300e6, 10].map(sizeText)).toEqual(["18 GB", "1,4 GB", "300 MB", "1 MB"])
})

import { describe, expect, it } from "vitest"

import { makeSession } from "@/test/session"
import type { SandboxView } from "./model"
import {
  excerpt,
  filterSandboxes,
  fold,
  hasCriteria,
  highlightParts,
  NO_CRITERIA,
  resultSummary,
  searchEntries,
  searchWords,
  waitingCount,
  type Criteria,
} from "./search"

const waiting = {
  kind: "question",
  text: "Posso apagar?",
  at: new Date("2026-12-20T11:00:00Z"),
  waiting: true,
} as const

const sandbox = (p: Partial<SandboxView>): SandboxView => {
  const id = p.id ?? "sbx-1"
  return {
    title: "",
    label: p.title || id,
    state: "running",
    connected: true,
    saveWip: false,
    ports: [],
    ...p,
    id,
    sessions: (p.sessions ?? []).map((s) => ({ ...s, sandboxId: id, key: `${id}/${s.name}` })),
  }
}

const login = sandbox({
  id: "sbx-login",
  title: "Autenticação com senha expirada",
  repoUrl: "https://gitlab.example.com/acme/api.git",
  branch: "fix/login",
  ownerId: "ana",
  ownerName: "Ana Souza",
  sessions: [
    makeSession({ name: "s1", label: "Corrigir o token", preview: ["$ go test", "ok  cobranca/pix"] }),
    makeSession({ name: "testes", label: "testes", alert: waiting }),
  ],
})
const billing = sandbox({
  id: "sbx-billing",
  title: "Cobrança mensal",
  state: "suspended",
  connected: false,
  ownerId: "beto",
  ownerName: "Beto",
})
const all = [login, billing]

const find = (c: Partial<Criteria>) => filterSandboxes(all, { ...NO_CRITERIA, ...c })
const ids = (c: Partial<Criteria>) => find(c).map((m) => m.sandbox.id)
const names = (c: Partial<Criteria>) => find(c).flatMap((m) => m.sessions.map((s) => s.name))

describe("texto", () => {
  it("ignora acento e maiúscula, e separa as palavras sem repetir", () => {
    expect(fold("Migração ÀÉ")).toBe("migracao ae")
    expect(searchWords("  Cobrança  PIX pix ")).toEqual(["cobranca", "pix"])
  })

  it("aceita o endereço do repositório colado inteiro", () => {
    expect(ids({ text: "https://gitlab.example.com/acme/api.git" })).toEqual(["sbx-login"])
    expect(ids({ text: "https" })).toEqual([])
  })

  it.each([
    ["Migração de dados", ["migracao"], "[Migração] de dados"],
    // A mesma palavra com o acento em um caractere separado.
    ["Migrac\u0327a\u0303o de dados", ["migracao"], "[Migrac\u0327a\u0303o] de dados"],
    ["api e API", ["api"], "[api] e [API]"],
    ["cobranca", ["cobra", "branca"], "[cobra][nca]"],
    ["cobranca", ["cobranca", "bra"], "[cobranca]"],
    ["🚀 pix", ["pix"], "🚀 [pix]"],
    ["nada", ["x"], "nada"],
  ])("destaca o trecho original em %s", (text, words, want) => {
    const got = highlightParts(text, words)
    expect(got.map((p) => (p.match ? `[${p.text}]` : p.text)).join("")).toBe(want)
  })

  it("corta o começo longo sem perder o trecho", () => {
    expect(excerpt("gitlab.example.com/acme/api", ["api"], 6)).toBe("…/acme/api")
    expect(excerpt("acme/api", ["api"], 6)).toBe("acme/api")
    expect(excerpt("sem o trecho procurado", ["x"], 6)).toBe("sem o trecho procurado")
    expect(excerpt("", ["x"], 6)).toBe("")
  })
})

describe("filterSandboxes", () => {
  it("sem critério, devolve tudo na mesma ordem", () => {
    expect(ids({})).toEqual(["sbx-login", "sbx-billing"])
    expect(names({})).toEqual(["s1", "testes"])
    expect(hasCriteria(NO_CRITERIA)).toBe(false)
    expect(hasCriteria({ text: "  ", state: null })).toBe(false)
    expect(hasCriteria({ text: "", state: null, ownerId: "ana" })).toBe(true)
  })

  it.each([
    ["autenticacao", undefined],
    ["acme/api", { label: "repositório", text: "gitlab.example.com/acme/api" }],
    ["fix/login", { label: "branch", text: "fix/login" }],
    ["souza", { label: "dono", text: "Ana Souza" }],
    ["sbx-login", { label: "id", text: "sbx-login" }],
  ])("a sandbox que casa com %s traz todas as sessões e diz por quê", (text, reason) => {
    const [match, ...rest] = find({ text })
    expect(rest).toEqual([])
    expect(match.sessions).toHaveLength(2)
    expect(match.reason).toEqual(reason)
  })

  it("procura no assunto, no nome e na saída da sessão, e mostra só a que casa", () => {
    expect(names({ text: "token" })).toEqual(["s1"])
    expect(find({ text: "token" })[0].sessionReasons["sbx-login/s1"]).toBeUndefined()
    expect(find({ text: "s1" })[0].sessionReasons["sbx-login/s1"]).toEqual({ label: "sessão", text: "s1" })
    expect(find({ text: "go test" })[0].sessionReasons["sbx-login/s1"]).toEqual({ label: "saída", text: "$ go test" })
  })

  it("soma as palavras, mesmo em campos diferentes", () => {
    const [match] = find({ text: "souza token" })
    expect(match.sessions.map((s) => s.name)).toEqual(["s1"])
    expect(match.reason).toEqual({ label: "dono", text: "Ana Souza" })
    expect(ids({ text: "souza cobranca mensal" })).toEqual([])
  })

  it("filtra por situação e por dono, junto com o texto", () => {
    expect(names({ state: "waiting" })).toEqual(["testes"])
    expect(ids({ state: "running" })).toEqual(["sbx-login"])
    expect(ids({ state: "suspended" })).toEqual(["sbx-billing"])
    expect(ids({ ownerId: "beto" })).toEqual(["sbx-billing"])
    expect(names({ state: "waiting", text: "token" })).toEqual([])
    expect(ids({ state: "waiting", ownerId: "beto" })).toEqual([])
  })

  it("não tira de 'só as minhas' a sandbox sem dono informado", () => {
    expect(filterSandboxes([sandbox({})], { ...NO_CRITERIA, ownerId: "ana" })).toHaveLength(1)
  })

  it("resume e conta quem espera no total", () => {
    expect(resultSummary(find({}))).toBe("2 sessões em 2 sandboxes")
    expect(resultSummary(find({ text: "token" }))).toBe("1 sessão em 1 sandbox")
    expect(resultSummary(find({ state: "suspended" }))).toBe("1 sandbox")
    expect(resultSummary([])).toBe("Nenhum resultado")
    expect(waitingCount(all)).toBe(1)
  })
})

describe("searchEntries", () => {
  const keys = (text: string, list = all) => searchEntries(list, text).map((e) => e.key)

  it("sem texto, começa por quem espera e termina nas sandboxes sem sessão", () => {
    expect(keys("")).toEqual(["sbx-login/testes", "sbx-login/s1", "sbx-billing"])
  })

  it("põe o título e o assunto antes da saída", () => {
    expect(keys("cobranca")).toEqual(["sbx-billing", "sbx-login/s1"])
    expect(searchEntries(all, "cobranca")[1].reason).toEqual({ label: "saída", text: "ok  cobranca/pix" })
  })

  it("põe o começo da palavra antes do meio", () => {
    const list = [sandbox({ id: "a", title: "Reapito" }), sandbox({ id: "b", title: "Nova api" })]
    expect(keys("api", list)).toEqual(["b", "a"])
  })

  it("explica pela saída mais recente", () => {
    const list = [sandbox({ sessions: [makeSession({ preview: ["erro antigo", "erro novo"] })] })]
    expect(searchEntries(list, "erro")[0].reason?.text).toBe("erro novo")
  })

  it("responde rápido com 200 sandboxes", () => {
    const preview = Array.from({ length: 10 }, (_, i) => `linha ${i} da saída com acentuação `.repeat(3))
    const many = Array.from({ length: 200 }, (_, i) =>
      sandbox({
        id: `sbx-${i}`,
        title: `Migração ${i}`,
        sessions: [makeSession({ preview }), makeSession({ name: "b", preview })],
      })
    )
    const start = performance.now()
    expect(searchEntries(many, "migracao acentuacao")).toHaveLength(400)
    // Folga grande: o que se quer pegar é uma regressão de ordem de grandeza.
    expect(performance.now() - start).toBeLessThan(500)
  })
})

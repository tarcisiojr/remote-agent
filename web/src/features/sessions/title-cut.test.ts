import { expect, it } from "vitest"

import { cutTitle } from "./title-cut"

/** O que sobra na tela com o mínimo de espaço. */
const seen = (title: string, others: string[]) => {
  const { head, tail, rest } = cutTitle(title, others)
  return tail ? `${[...head].slice(0, 6).join("")}…${tail}${rest && "…"}` : head
}

it("não divide título que cabe inteiro", () => {
  expect(cutTitle("fix-auth", [])).toEqual({ head: "fix-auth", tail: "", rest: "" })
})

it("as partes somam o título, sem partir um emoji", () => {
  const title = "Corrigir o login 🔐🔐🔐🔐🔐"
  const { head, tail, rest } = cutTitle(title, [])
  expect(head + tail + rest).toBe(title)
  expect(tail).toBe("🔐🔐🔐🔐🔐")
})

it.each([
  ["fim diferente", ["issue-12-corrigir-login", "issue-12-corrigir-senha"]],
  ["só o meio muda", ["issue-12-api-corrigir", "issue-12-web-corrigir", "issue-12-cli-corrigir"]],
  ["um é o começo do outro", ["issue-12-corrigir", "issue-12-corrigir-corrigir", "issue-12-corrigir-login"]],
])("sessões parecidas ficam diferentes no corte: %s", (_, titles) => {
  const cuts = titles.map((t) => seen(t, titles))
  expect(new Set(cuts).size).toBe(titles.length)
})

it("sem trecho próprio, mostra o fim", () => {
  expect(seen("aaaaaaaaaaaaaaa", ["aaaaaaaaaaaaaaaa"])).toBe("aaaaaa…aaaaa")
  // Dois títulos iguais não têm como se distinguir pelo texto.
  expect(seen("issue-12-corrigir", ["issue-12-corrigir"])).toBe("issue-…rigir")
})

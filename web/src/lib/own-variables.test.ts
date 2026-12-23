import { expect, it } from "vitest"

import { leftOut, sameChoice, validChoice, variablesSummary } from "./own-variables"

it("a escolha pelo nome precisa de ao menos uma", () => {
  expect(validChoice({ mode: "none" })).toBe(true)
  expect(validChoice({ mode: "all" })).toBe(true)
  expect(validChoice({ mode: "named", names: [] })).toBe(false)
  expect(validChoice({ mode: "named", names: ["A"] })).toBe(true)
})

it("a ordem dos nomes não conta como mudança", () => {
  expect(sameChoice({ mode: "named", names: ["A", "B"] }, { mode: "named", names: ["B", "A"] })).toBe(true)
  expect(sameChoice({ mode: "named", names: ["A"] }, { mode: "named", names: ["B"] })).toBe(false)
  expect(sameChoice({ mode: "none" }, { mode: "all" })).toBe(false)
})

it("diz quais chaves do agente ficariam de fora", () => {
  expect(leftOut({ mode: "all" }, ["CHAVE"])).toEqual([])
  expect(leftOut({ mode: "none" }, ["CHAVE"])).toEqual(["CHAVE"])
  expect(leftOut({ mode: "named", names: ["CHAVE"] }, ["CHAVE", "OUTRA"])).toEqual(["OUTRA"])
  expect(leftOut({ mode: "none" }, undefined)).toEqual([])
})

it("resume ao dono com a quantidade, e aos outros só com o modo", () => {
  expect(variablesSummary({ variables: { mode: "none" } })).toBe("Não recebe as suas variáveis")
  expect(variablesSummary({ variables: { mode: "named", names: ["A"] } })).toBe("Recebe 1 variável sua")
  expect(variablesSummary({ variables: { mode: "named", names: ["A", "B"] } })).toBe("Recebe 2 variáveis suas")
  expect(variablesSummary({ variablesMode: "all" })).toBe("Recebe todas as variáveis do dono")
  expect(variablesSummary({})).toBe("Não recebe as variáveis do dono")
})

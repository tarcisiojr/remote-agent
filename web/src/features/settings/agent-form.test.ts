import { expect, it } from "vitest"

import { agentSlug, joinArgs, splitArgs, splitList } from "./agent-form"

it("separa o comando como o shell", () => {
  expect(splitArgs(`acme  launch --perfil "dev time" 'a"b' ""`)).toEqual([
    "acme",
    "launch",
    "--perfil",
    "dev time",
    'a"b',
    "",
  ])
  expect(splitArgs("  ")).toEqual([])
  expect(splitArgs(`acme "sem fim`)).toBeNull()
})

it("mostra os argumentos de volta", () => {
  expect(joinArgs(["acme", "dev time", 'x"y', ""])).toBe(`acme "dev time" "x'y" ""`)
})

it("sugere o identificador pelo nome", () => {
  expect(agentSlug("  Ação Launcher 2 ")).toBe("acao-launcher-2")
  expect(agentSlug("123 Codex")).toBe("codex")
  expect(agentSlug("a".repeat(40))).toHaveLength(31)
})

it("separa listas", () => {
  expect(splitList("a.com\nb.com, c.com  ")).toEqual(["a.com", "b.com", "c.com"])
})

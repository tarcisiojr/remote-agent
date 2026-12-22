import { expect, it } from "vitest"

import type { Blueprint } from "@/lib/api"
import { AUTO_BLUEPRINT, blueprintItems, describeBlueprint } from "./blueprint-choice"

const linux: Blueprint = {
  id: "linux",
  name: "Linux",
  description: "Básico",
  sessionInit: "claude",
  memoryMb: 2048,
  source: "builtin",
  can: [],
}

it("oferece o automático primeiro, mesmo antes de a lista chegar", () => {
  expect(blueprintItems().map((i) => i.value)).toEqual([AUTO_BLUEPRINT])
  expect(blueprintItems([linux]).map((i) => i.label)).toEqual(["Automático", "Linux"])
})

it("explica cada escolha", () => {
  expect(describeBlueprint(AUTO_BLUEPRINT, [linux])).toContain("Sem um ainda, Linux.")
  expect(describeBlueprint(AUTO_BLUEPRINT)).toContain("o padrão do catálogo")
  expect(describeBlueprint("linux", [linux])).toBe("Básico")
  expect(describeBlueprint("sumiu", [linux])).toBe("")
})

import { expect, it } from "vitest"

import type { Blueprint } from "@/lib/api"
import { AUTO_BLUEPRINT, blueprintItems, describeBlueprint, mayKeepBranch } from "./blueprint-choice"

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

it("um blueprint salvo pode manter o branch dele", () => {
  const url = "https://git.example.com/acme/loja.git"
  const saved = (repo?: string) => [{ ...linux, id: "salvo", source: "snapshot" as const, repo }]
  expect(mayKeepBranch("auto", url, saved("git.example.com/acme/loja"))).toBe(true)
  expect(mayKeepBranch("auto", url, saved())).toBe(true)
  expect(mayKeepBranch("auto", url, saved("git.example.com/acme/outro"))).toBe(false)
  expect(mayKeepBranch("salvo", url, saved("git.example.com/acme/outro"))).toBe(true)
  expect(mayKeepBranch("linux", url, saved())).toBe(false)
  expect(mayKeepBranch("auto", url)).toBe(true)
})

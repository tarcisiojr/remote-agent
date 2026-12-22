import { expect, it } from "vitest"

import { effectiveAuthorship, labelError } from "./authorship"

it("junta a organização e o time, com a origem de cada valor", () => {
  expect(effectiveAuthorship().commit).toEqual({ value: true, origin: "installation" })
  const org = { commit: false, comment: false, label: "agente", teamsChange: true }
  const p = effectiveAuthorship(org, { commit: true, comment: false, label: "" })
  expect(p.commit).toEqual({ value: true, origin: "team" })
  expect(p.comment).toEqual({ value: false, origin: "organization" })
  expect(p.label).toEqual({ value: "", origin: "team" })
  expect(effectiveAuthorship({ ...org, teamsChange: false }, { commit: true }).commit.value).toBe(false)
})

it("recusa a label que a API recusaria", () => {
  expect(labelError("feito por agente")).toBeUndefined()
  expect(labelError("a,b")).toContain("vírgula")
  expect(labelError("é".repeat(65))).toContain("64")
})

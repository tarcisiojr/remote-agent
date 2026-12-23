import { expect, it } from "vitest"

import { createDemoApi } from "./demo-api"

it("a demonstração compara, aplica e exporta como o control plane", async () => {
  const api = createDemoApi()
  const before = await api.comparePolicy({ profile: "restricted" })
  expect(before.changes.find((c) => c.rule === "sandbox.docker")).toMatchObject({ to: false, direction: "tightened" })
  expect(before.changes.filter((c) => c.direction === "loosened")).toEqual([])
  expect(before.kept.map((k) => k.rule)).toContain("git.protected")

  await api.applyPolicy({ profile: "restricted" }, before.revision)
  expect((await api.getOrganization()).policy.sandbox?.docker).toBe(false)
  expect((await api.getApiTokenPolicy()).enabled).toBe(false)
  await expect(api.applyPolicy({ profile: "standard" }, before.revision)).rejects.toMatchObject({ status: 409 })

  const back = await api.comparePolicy({ profile: "standard" })
  const direction = (rule: string) => back.changes.find((c) => c.rule === rule)?.direction
  expect(direction("noWebhooks")).toBe("loosened")
  expect(direction("blueprints.blockFrom")).toBe("loosened")
  expect(direction("git.protected")).toBe("loosened")
  expect(direction("authorship.sessionLink")).toBe("loosened")

  const file = JSON.stringify(await api.exportPolicy())
  expect(await api.comparePolicy({ file })).toMatchObject({ changes: [], kept: [], stricter: [] })
})

it("um arquivo que não serve é recusado, dizendo onde", async () => {
  const api = createDemoApi()
  const refused = (file: string) => expect(api.comparePolicy({ file })).rejects
  await refused("{").toThrow("não é um JSON válido")
  await refused("{}").toThrow("não é uma política")
  await refused('{"format":"remote-agents/policy","rules":{"sandbox":{"gpu":true}}}').toThrow("rules.sandbox.gpu")
})

import { expect, it } from "vitest"

import { listenSummary } from "./listen"

it("resume o que aciona o gatilho", () => {
  expect(listenSummary({ listen: "mention", mention: "@agente" })).toBe("Comentários com @agente")
  expect(listenSummary({ listen: "all", mention: "" })).toContain("decide")
  expect(listenSummary({ listen: "task", mention: "" })).toContain("tarefa")
})

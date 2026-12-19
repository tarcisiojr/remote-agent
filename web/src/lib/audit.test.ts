import { expect, it } from "vitest"

import { auditLabel } from "./audit"

it("traduz ações conhecidas e mostra o código das demais", () => {
  expect(auditLabel("sandbox.create")).toBe("criou a sandbox")
  expect(auditLabel("algo.novo")).toBe("algo.novo")
})

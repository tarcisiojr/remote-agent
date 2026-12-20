import { describe, expect, it } from "vitest"

import { authHeader, curlExample, DATADOG_PAYLOAD, isTool, sourceName } from "./trigger-source"

describe("origem dos gatilhos", () => {
  it("separa ferramentas de servidores de código", () => {
    expect(isTool("grafana")).toBe(true)
    expect(isTool("github")).toBe(false)
    expect(sourceName("datadog")).toBe("Datadog")
    expect(sourceName("gitlab")).toBe("GitLab")
  })

  it("monta o que se cola em cada ferramenta", () => {
    expect(JSON.parse(DATADOG_PAYLOAD)).toMatchObject({ cycle: "$ALERT_CYCLE_KEY", link: "$LINK" })
    expect(JSON.parse(authHeader("abc"))).toEqual({ Authorization: "Bearer abc" })
    expect(curlExample("https://x/y", "abc")).toContain("Bearer abc")
  })
})

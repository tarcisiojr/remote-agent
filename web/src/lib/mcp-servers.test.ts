import { expect, it } from "vitest"

import type { Agent, McpServer } from "./api"
import { mcpBlocked, mcpReason, mcpRequest, sameServer, withoutMcp } from "./mcp-servers"

it("a credencial guardada só vale para o mesmo servidor", () => {
  expect(sameServer("https://mcp.example.com/a", "https://MCP.example.com/b")).toBe(true)
  expect(sameServer("https://mcp.example.com", "https://mcp.example.com:443/b")).toBe(true)
  expect(sameServer("https://mcp.example.com", "https://mcp.example.com:8443")).toBe(false)
  expect(sameServer("https://mcp.example.com", "http://mcp.example.com")).toBe(false)
  expect(sameServer("", "")).toBe(false)
})

it("mudar uma opção não manda valor de cabeçalho", () => {
  const server = {
    id: "m1",
    name: "docs",
    description: "d",
    url: "u",
    headers: ["A"],
    tools: ["t"],
    enabled: true,
    unattended: false,
    version: 3,
  }
  expect(mcpRequest(server as unknown as McpServer)).toEqual({
    name: "docs",
    description: "d",
    url: "u",
    headers: [{ name: "A" }],
    tools: ["t"],
    enabled: true,
    unattended: false,
    version: 3,
  })
})

it("diz quais agentes homologados ficam sem os servidores", () => {
  const agent = (p: Partial<Agent>) => ({ name: "X", enabled: true, mcpServers: false, ...p }) as Agent
  expect(
    withoutMcp([
      agent({ name: "Codex" }),
      agent({ name: "Codex: entrar", loginOf: "codex" }),
      agent({ enabled: false }),
      agent({ mcpServers: true }),
    ])
  ).toEqual(["Codex"])
})

it("explica cada motivo com o que fazer", () => {
  for (const r of ["policy", "network", "secret", "name", "team"] as const) expect(mcpBlocked(r)).toBeTruthy()
  expect(mcpReason("network")).toContain("Rede")
  expect(mcpReason("denied")).toContain("credencial")
})

import { expect, it } from "vitest"

import { demoProfiles } from "./demo-profiles"

const req = {
  name: "novo",
  description: "d",
  url: "https://mcp.example.com/mcp",
  headers: [{ name: "Authorization", value: "Bearer x" }],
  tools: ["buscar"],
  enabled: true,
  unattended: false,
}

it("cadastra, muda, testa e apaga, sem guardar o valor", async () => {
  const api = demoProfiles(() => 0)
  const made = await api.createMcpServer("me", req)
  expect(made).toMatchObject({ level: "person", headers: ["Authorization"], ready: true })
  expect(JSON.stringify(await api.listMcpServers("me"))).not.toContain("Bearer")
  await expect(api.createMcpServer("me", req)).rejects.toThrow("já tem um servidor")
  expect((await api.testMcpServer(made.id)).tools.map((t) => t.allowed)).toEqual([true, false, false])
  expect(await api.updateMcpServer(made.id, { ...req, enabled: false })).toMatchObject({ enabled: false })
  await api.deleteMcpServer(made.id)
  await expect(api.testMcpServer(made.id)).rejects.toThrow("não existe")
})

it("mostra o que mudou até alguém testar, e o destino fora da rede", async () => {
  const api = demoProfiles(() => 0)
  const [docs] = (await api.listMcpServers("organization")).items
  expect(docs.changed).toEqual(["comentar"])
  expect((await api.testMcpServer(docs.id)).tools.filter((t) => t.changed)).toHaveLength(1)
  expect((await api.listMcpServers("organization")).items[0].changed).toEqual([])
  const [errors] = (await api.listMcpServers("team-pagamentos")).items
  expect(await api.testMcpServer(errors.id)).toEqual({ tools: [], reason: "network" })
  await api.setProfilePolicy({ ...(await api.getProfilePolicy()), personalMcp: false })
  expect((await api.listMcpServers("me")).allowed).toBe(false)
  expect((await api.previewProfile("team-pagamentos", "")).mcpServers.map((s) => s.name)).toEqual([
    "documentacao",
    "erros",
  ])
})

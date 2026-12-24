import { expect, it } from "vitest"

import { demoProfiles } from "./demo-profiles"

const req = {
  name: "novo",
  description: "d",
  url: "https://mcp.example.com/mcp",
  auth: "headers" as const,
  scopes: [],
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
  expect(await api.updateMcpServer(made.id, { ...req, enabled: false, version: 1 })).toMatchObject({
    enabled: false,
    version: 2,
  })
  await expect(api.updateMcpServer(made.id, { ...req, version: 1 })).rejects.toMatchObject({ status: 409 })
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
    "tarefas",
    "erros",
  ])
})

it("o nome repetido diz de quem é o que chega", async () => {
  const api = demoProfiles(() => 0)
  await api.createMcpServer("me", { ...req, name: "documentacao" })
  await api.createMcpServer("me", { ...req, name: "erros" })
  expect((await api.listMcpServers("me")).items.map((s) => s.blocked)).toEqual(["name", "team"])
  const servers = (await api.previewProfile("team-pagamentos", "")).mcpServers
  expect(servers.map((s) => [s.name, s.level, s.blocked])).toEqual([
    ["documentacao", "organization", undefined],
    ["tarefas", "organization", undefined],
    ["erros", "team", "network"],
  ])
})

it("aprova o login, conecta, escolhe as tarefas e desfaz", async () => {
  const api = demoProfiles(() => 0)
  const oauth = { ...req, auth: "oauth" as const, headers: [], scopes: ["ler"], clientSecret: "segredo" }
  const made = await api.createMcpServer("organization", oauth)
  expect(JSON.stringify(made)).not.toContain("segredo")
  const seen = async () => (await api.listMcpServers("organization")).items.find((s) => s.id === made.id)
  expect(await seen()).toMatchObject({ blocked: "issuer", login: { state: "none" } })
  const { login, tools } = await api.testMcpServer(made.id)
  expect([login?.approved, tools]).toEqual([false, []])
  await api.approveMcpIssuer(made.id, login!.issuer)
  expect((await seen())?.blocked).toBeUndefined()
  const { url, host } = await api.connectMcp(made.id)
  expect(host).toBe("login.example.com")
  const id = new URLSearchParams(url).get("mcp_login")!
  expect(await api.getMcpAuthorization(id)).toMatchObject({ state: "connected", server: "novo" })
  expect(await api.setMcpLoginTasks(made.id, true)).toMatchObject({ unattended: true, scopes: ["ler"] })
  expect((await api.testMcpServer(made.id)).tools).toHaveLength(3)
  // Outro endereço é outro servidor: a conexão de antes não vale nele.
  await api.updateMcpServer(made.id, { ...oauth, url: "https://outro.example.com/mcp", version: 2 })
  expect(await seen()).toMatchObject({ blocked: "issuer", login: { state: "none" } })
  await expect(api.disconnectMcp(made.id)).rejects.toMatchObject({ status: 404 })
  const [stopped] = await api.listMcpLogins()
  expect(stopped).toMatchObject({ server: "tarefas", state: "connected" })
  expect(await api.disconnectMcp(stopped.serverId)).toMatchObject({ revocation: "revoked" })
  await api.setProfilePolicy({ ...(await api.getProfilePolicy()), mcpLogins: false })
  expect((await seen())?.blocked).toBe("logins")
})

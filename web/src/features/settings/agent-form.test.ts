import { expect, it } from "vitest"

import { agentSlug, draftOf, inputOf, joinArgs, loginError, splitArgs, splitList } from "./agent-form"

it("separa o comando como o shell", () => {
  expect(splitArgs(`acme  launch --perfil "dev time" 'a"b' ""`)).toEqual([
    "acme",
    "launch",
    "--perfil",
    "dev time",
    'a"b',
    "",
  ])
  expect(splitArgs("  ")).toEqual([])
  expect(splitArgs(`acme "sem fim`)).toBeNull()
})

it("mostra os argumentos de volta", () => {
  expect(joinArgs(["acme", "dev time", 'x"y', ""])).toBe(`acme "dev time" "x'y" ""`)
})

it("sugere o identificador pelo nome", () => {
  expect(agentSlug("  Ação Launcher 2 ")).toBe("acao-launcher-2")
  expect(agentSlug("123 Codex")).toBe("codex")
  expect(agentSlug("a".repeat(40))).toHaveLength(31)
})

it("separa listas", () => {
  expect(splitList("a.com\nb.com, c.com  ")).toEqual(["a.com", "b.com", "c.com"])
})

it("confere o comando de login", () => {
  const args = ["acme", "launch"]
  expect(loginError(args, [])).toBeNull()
  expect(loginError(args, ["acme", "login"])).toBeNull()
  expect(loginError(args, null)).toBe("Feche as aspas.")
  expect(loginError(args, ["bash"])).toContain("mesmo executável")
  expect(loginError(args, ["acme", "launch"])).toContain("diferente")
  expect(loginError(null, ["acme", "login"])).toBeNull()
})

it("leva o login, o estado e os destinos de instalação do agente ao formulário e de volta", () => {
  const agent = {
    id: "acme",
    name: "Acme",
    args: ["acme", "launch"],
    command: "acme launch",
    prompt: "argument" as const,
    hosts: [],
    env: [],
    custom: true,
    enabled: false,
    mcpServers: true,
    default: false,
    installHosts: ["a.acme.com", "b.acme.com"],
    login: ["acme", "login", "dev time"],
    stateEnv: "ACME_HOME",
  }
  const draft = draftOf(agent)
  expect(draft).toMatchObject({ installHosts: "a.acme.com\nb.acme.com", login: 'acme login "dev time"' })
  expect(inputOf(draft, agent.args, agent.login)).toMatchObject({
    installHosts: agent.installHosts,
    login: agent.login,
    stateEnv: "ACME_HOME",
  })
  expect(inputOf(draftOf(), ["acme"])).toMatchObject({ installHosts: [], login: [], stateEnv: "" })
})

import { describe, expect, it } from "vitest"

import type { Agent, ApiToken, LoginProvider, Memory, ProfileItem, Schedule, Trigger, Webhook } from "@/lib/api"
import { account } from "@/test/render"
import { scopeResources } from "@/lib/api-tokens"
import {
  agentCopy,
  connectionCopy,
  noteCopy,
  providerCopy,
  scheduleCopy,
  skillCopy,
  tokenCopy,
  triggerCopy,
  webhookCopy,
} from "./drafts"

const ctx = { meId: "ana", shareTeams: ["team-web"] }
const SECRET = "nao-pode-sair"
/** Campos que a API não manda hoje; se um dia mandar, não vão para a cópia. */
const leaked = {
  secret: SECRET,
  token: SECRET,
  clientSecret: SECRET,
  webhookUrl: SECRET,
  buildLog: SECRET,
  novo: SECRET,
}

const acme = {
  id: "acme",
  name: "Acme",
  args: ["acme", "--perfil", "dev time"],
  command: "acme --perfil 'dev time'",
  base: "claude",
  prompt: "option",
  promptFlag: "--msg",
  hosts: ["llm.acme.com"],
  env: ["ACME_TOKEN"],
  install: "RUN true",
  installHosts: ["dl.acme.com"],
  login: ["acme", "login"],
  stateEnv: "ACME_HOME",
  custom: true,
  enabled: true,
  mcpServers: true,
  default: true,
  build: "ready",
  ...leaked,
} as Agent
const schedule = {
  id: "sch-1",
  name: "Deps",
  repoUrl: "https://github.com/acme/api",
  blueprint: "auto",
  agent: "acme",
  permissionMode: "plan",
  instructions: "Atualize",
  cron: "0 9 * * 1",
  timeZone: "UTC",
  paused: false,
  connectionId: "con-1",
  ownerId: "ana",
  teamId: "team-web",
  can: [],
  nextRunAt: null,
  blocked: "",
  lastEvent: "",
  lastEventAt: null,
  ...leaked,
} as Schedule
const trigger = {
  id: "trg-1",
  provider: "gitlab",
  name: "",
  repoUrl: "https://gitlab.com/acme/api",
  label: "agent",
  blueprint: "auto",
  agent: "",
  warm: 2,
  permissionMode: "plan",
  allowedUsers: ["bia"],
  instructions: "Corrija",
  listen: "all",
  mention: "@bot",
  connectionId: "con-1",
  ownerId: "ana",
  teamId: "team-web",
  can: [],
  blocked: "",
  createdAt: "",
  lastEvent: "",
  lastEventAt: null,
  flow: null,
  flowError: "",
  ...leaked,
} as Trigger
const hook = {
  id: "whk-1",
  name: "CI",
  scope: "team",
  teamId: "team-web",
  ownerId: "ana",
  owner: "Ana",
  url: "https://ci.example.com/x",
  host: "ci.example.com",
  events: ["task.failed"],
  state: "active",
  createdAt: "",
  can: [],
  ...leaked,
} as Webhook
const note = {
  id: "m1",
  repo: "github.com/acme/api",
  title: "Testes",
  summary: "make check",
  content: "Detalhes",
  teamId: "team-web",
  byAgent: true,
  createdAt: "",
  updatedAt: "",
  can: [],
  ...leaked,
} as Memory
const google = {
  id: "lp-1",
  name: "Google",
  kind: "google",
  issuerUrl: "",
  clientId: "cliente",
  allowed: ["example.com"],
  adminRole: "",
  requireAcr: [],
  requireAmr: [],
  enabled: true,
  ...leaked,
} as LoginProvider
const token = { id: "tok-1", name: "CI", scopes: ["sandboxes:write", "tasks:read"], ...leaked } as unknown as ApiToken
const skill = {
  id: "p1",
  name: "deploy",
  files: { "SKILL.md": "---\nname: deploy\ndescription: Publica\n---\n\nname: deploy", "ref.md": "rotas" },
  ...leaked,
} as unknown as ProfileItem
const resources = scopeResources({ can: ["agents:use"] })

it("nenhum segredo sai daqui", () => {
  const drafts = [
    agentCopy(acme, [acme]),
    scheduleCopy(schedule, [schedule], ctx),
    triggerCopy(trigger, [trigger], ctx),
    webhookCopy(hook, [hook]),
    noteCopy(note, [note], ctx),
    providerCopy(google, [google]),
    connectionCopy({ ...account(), ...leaked }, []),
    tokenCopy(token, [token], resources),
    skillCopy(skill, [skill]),
  ]
  expect(JSON.stringify(drafts)).not.toContain(SECRET)
})

describe("agente", () => {
  it("leva o cadastro inteiro com nome e identificador novos", () => {
    expect(agentCopy(acme, [acme])).toEqual({
      name: "Acme (cópia)",
      id: "acme-copia",
      command: 'acme --perfil "dev time"',
      base: "claude",
      prompt: "option",
      promptFlag: "--msg",
      hosts: "llm.acme.com",
      env: "ACME_TOKEN",
      install: "RUN true",
      installHosts: "dl.acme.com",
      login: "acme login",
      stateEnv: "ACME_HOME",
    })
  })

  it("o da plataforma vira a base da cópia", () => {
    const claude = { ...acme, id: "claude", name: "Claude Code", args: ["claude"], base: "", custom: false } as Agent
    expect(agentCopy(claude, [claude])).toMatchObject({ id: "claude-copia", command: "claude", base: "claude" })
  })
})

it("o agendamento nasce pausado", () => {
  expect(scheduleCopy(schedule, [schedule], ctx)).toEqual({
    name: "Deps (cópia)",
    repoUrl: "https://github.com/acme/api",
    blueprint: "auto",
    agent: "acme",
    permissionMode: "plan",
    instructions: "Atualize",
    cron: "0 9 * * 1",
    timeZone: "UTC",
    paused: true,
    connectionId: "con-1",
    teamId: "team-web",
  })
})

it("do que é de um colega não vêm a conta, quem ele liberou nem um time em que não dá para criar", () => {
  const his = { ownerId: "bia", teamId: "team-outro" }
  expect(scheduleCopy({ ...schedule, ...his }, [], ctx)).toMatchObject({ connectionId: "", teamId: "" })
  expect(triggerCopy({ ...trigger, ...his }, [], ctx)).toMatchObject({ connectionId: "", teamId: "", allowedUsers: [] })
  expect(noteCopy({ ...note, ...his }, [], ctx)).toMatchObject({ teamId: "" })
})

it("o gatilho vem sem o endereço e sem as sandboxes de reserva", () => {
  expect(triggerCopy(trigger, [trigger], ctx)).toEqual({
    source: "repo",
    name: "",
    repoUrl: "https://gitlab.com/acme/api",
    label: "agent",
    blueprint: "auto",
    agent: "",
    permissionMode: "plan",
    allowedUsers: ["bia"],
    instructions: "Corrija",
    listen: "all",
    mention: "@bot",
    connectionId: "con-1",
    teamId: "team-web",
  })
  const grafana = { ...trigger, provider: "grafana", name: "Alertas" } as Trigger
  expect(triggerCopy(grafana, [grafana], ctx)).toMatchObject({ source: "grafana", name: "Alertas (cópia)" })
})

it("o webhook leva o destino, o alcance e os eventos", () => {
  const want = { name: "CI (cópia)", url: "https://ci.example.com/x", scope: "team:team-web", events: ["task.failed"] }
  expect(webhookCopy(hook, [hook])).toEqual(want)
  expect(webhookCopy({ ...hook, scope: "personal", url: undefined }, [])).toMatchObject({ scope: "personal", url: "" })
})

it("a nota leva o texto e o repositório", () => {
  expect(noteCopy(note, [note], ctx)).toEqual({
    title: "Testes (cópia)",
    summary: "make check",
    content: "Detalhes",
    repoUrl: "https://github.com/acme/api",
    teamId: "team-web",
  })
  expect(noteCopy({ ...note, repo: "", content: undefined }, [], ctx)).toMatchObject({ repoUrl: "", content: "" })
})

it("o provedor de login nasce desligado", () => {
  expect(providerCopy(google, [google])).toEqual({
    name: "Google (cópia)",
    kind: "google",
    issuerUrl: "",
    clientId: "cliente",
    allowed: ["example.com"],
    adminRole: "",
    requireAcr: [],
    requireAmr: [],
    enabled: false,
  })
})

it("a conta de código não leva a preferência nem o padrão", () => {
  const from = account({ scopes: ["acme"], repositories: { all: false, only: ["gitlab.com/acme"] } })
  expect(connectionCopy(from, [from])).toEqual({
    provider: "gitlab",
    name: "Trabalho (cópia)",
    baseUrl: "https://gitlab.com",
    repositories: { all: false, only: ["gitlab.com/acme"] },
  })
})

it("o token só leva o que a pessoa ainda pode dar", () => {
  expect(tokenCopy(token, [token], resources)).toEqual({
    name: "CI (cópia)",
    levels: { sandboxes: "write", tasks: "read" },
  })
  const wide = { ...token, scopes: ["audit:read", "tasks:write", "profile:read"] }
  // Sem a auditoria, que ela perdeu, e sem alterar tarefas, que ninguém dá.
  expect(tokenCopy(wide, [], resources).levels).toEqual({ profile: "read" })
})

it("a skill troca de nome só no cabeçalho", () => {
  expect(skillCopy(skill, [skill])).toEqual({
    "SKILL.md": "---\nname: deploy-copia\ndescription: Publica\n---\n\nname: deploy",
    "ref.md": "rotas",
  })
  expect(skillCopy({ ...skill, files: undefined }, [])).toEqual({})
})

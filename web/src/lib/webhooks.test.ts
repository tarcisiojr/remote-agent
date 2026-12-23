import { readdirSync, readFileSync } from "node:fs"
import { resolve } from "node:path"
import { expect, it } from "vitest"

import { ANA, TEAM_WEB } from "@/test/render"
import type { Webhook, WebhookDelivery } from "./api"
import { WEBHOOK_EXAMPLES } from "./webhook-examples"
import {
  auditGap,
  deliveryOutcome,
  EVENT_GROUPS,
  eventCount,
  eventGroups,
  eventLabel,
  parseHosts,
  prettyBody,
  scopeLabel,
  scopeOptions,
  webhookHealth,
} from "./webhooks"

const REPO = resolve(import.meta.dirname, "../../..")
const hook = (w: Partial<Webhook> = {}): Webhook => ({
  id: "whk-1",
  name: "CI",
  scope: "personal",
  ownerId: "ana",
  owner: "Ana",
  host: "ci.example.com",
  events: ["task.failed"],
  state: "active",
  createdAt: "2026-12-01T00:00:00Z",
  can: [],
  ...w,
})
const delivery = (d: Partial<WebhookDelivery> = {}): WebhookDelivery => ({
  id: "whd-1",
  eventId: "evt-1",
  type: "task.failed",
  status: "failed",
  manual: false,
  attempts: 1,
  createdAt: "2026-12-01T00:00:00Z",
  ...d,
})

it("oferece todos os eventos que a API publica", () => {
  const spec = JSON.parse(readFileSync(resolve(REPO, "docs/api/openapi.json"), "utf8")) as { webhooks: object }
  const offered = EVENT_GROUPS.flatMap((g) => g.events.map((e) => e.type))
  expect([...offered, "ping"].sort()).toEqual(Object.keys(spec.webhooks).sort())
})

it("mostra os exemplos do repositório como estão", () => {
  const dir = resolve(REPO, "examples/webhooks")
  expect(readdirSync(dir)).toEqual(expect.arrayContaining(WEBHOOK_EXAMPLES.map((e) => e.file)))
  for (const e of WEBHOOK_EXAMPLES) expect(e.code).toBe(readFileSync(resolve(dir, e.file), "utf8"))
})

it("descreve os eventos em palavras", () => {
  expect(eventLabel("ping")).toBe("Teste")
  expect(eventLabel("sandbox.novo")).toBe("sandbox.novo")
  expect(eventCount(["task.failed"], "personal")).toBe("Uma tarefa falhou")
  expect(eventCount(["task.failed", "task.started"], "team")).toBe("2 eventos")
  // A auditoria só existe no da organização: nos outros, "todos" não a promete.
  for (const scope of ["personal", "team", "organization"]) {
    const all = eventGroups(scope).flatMap((g) => g.events.map((e) => e.type))
    expect(all.includes("audit.recorded")).toBe(scope === "organization")
    expect(eventCount(all, scope)).toBe("todos os eventos")
  }
})

it("oferece o time só a quem o cuida, e a organização só a quem a administra", () => {
  const values = (me: Partial<typeof ANA>) => scopeOptions({ ...ANA, ...me }).map((s) => s.value)
  expect(values({ teams: [TEAM_WEB] })).toEqual(["personal"])
  const cared = { ...TEAM_WEB, can: ["team:webhooks"] }
  expect(values({ teams: [cared], can: ["webhooks:manage"] })).toEqual(["personal", "team:team-web", "organization"])
})

it("diz de quem são os eventos", () => {
  const me = { teams: [TEAM_WEB] }
  expect(scopeLabel(hook(), me)).toBe("recursos do dono")
  expect(scopeLabel(hook({ scope: "organization" }), me)).toBe("toda a organização")
  expect(scopeLabel(hook({ scope: "team", teamId: "team-web" }), me)).toBe("time Web")
  expect(scopeLabel(hook({ scope: "team", teamId: "outro" }), me)).toBe("um time")
  expect(scopeLabel(hook({ scope: "team" }), me)).toBe("time apagado")
})

it("resume a saúde do webhook", () => {
  const at = "2026-12-01T00:00:00Z"
  for (const [w, health] of [
    [{}, "new"],
    [{ lastDeliveredAt: at }, "ok"],
    [{ lastDeliveredAt: at, failingSince: at }, "failing"],
    [{ state: "paused", blocked: "policy" }, "paused"],
    [{ state: "failed", failingSince: at }, "stopped"],
    [{ state: "gone" }, "stopped"],
    [{ blocked: "policy", failingSince: at }, "blocked"],
    [{ blocked: "host" }, "blocked"],
    [{ blocked: "access" }, "blocked"],
    [{ blocked: "team" }, "blocked"],
  ] as [Partial<Webhook>, string][]) {
    expect(webhookHealth(hook(w)).health, JSON.stringify(w)).toBe(health)
  }
})

it("resume a última tentativa", () => {
  expect(deliveryOutcome(delivery({ attempts: 0 }))).toBe("")
  expect(deliveryOutcome(delivery({ statusCode: 204, durationMs: 0 }))).toBe("Resposta (204) · 0 ms")
  expect(deliveryOutcome(delivery({ error: "rejected", statusCode: 500, durationMs: 12, attempts: 3 }))).toBe(
    "O destino recusou (500) · 12 ms · 3 tentativas"
  )
})

it("lê os destinos digitados e formata o corpo", () => {
  expect(parseHosts(" CI.example.com, .example.org\nci.example.com\n")).toEqual(["ci.example.com", ".example.org"])
  expect(parseHosts("")).toEqual([])
  expect(prettyBody('{"a":1}')).toBe('{\n  "a": 1\n}')
  expect(prettyBody("texto")).toBe("texto")
})

it("diz o que faltou da auditoria, e tira da linha o que é antigo", () => {
  const now = Date.parse("2026-02-01T12:00:00Z")
  const gap = (since: string, until?: string, events = ["audit.recorded"]) =>
    auditGap({ events, auditGap: { since, until } }, now)
  expect(auditGap({ events: [] }, now)).toBeNull()
  expect(gap("2026-01-10T12:00:00Z")?.text).toMatch(/^sem a auditoria desde 10\/01\/2026/)
  expect(gap("2026-01-10T12:00:00Z", "2026-01-12T12:00:00Z")?.text).toMatch(/^faltam registros de 10\/01.* a 12\/01/)
  expect(gap("2026-01-10T12:00:00Z", "2026-01-10T12:00:00Z")?.text).toMatch(/^faltam registros em 10\/01/)
  expect(gap("2025-11-10T12:00:00Z")?.text).toMatch(/^sem a auditoria/)
  expect(gap("2025-11-10T12:00:00Z", undefined, ["task.failed"])?.text).toBeUndefined()
  const old = gap("2025-11-10T12:00:00Z", "2025-11-12T12:00:00Z")
  expect(old?.text).toBeUndefined()
  expect(old?.help).toMatch(/Auditoria → Exportar/)
})

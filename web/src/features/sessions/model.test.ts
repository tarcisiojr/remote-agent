import { describe, expect, it } from "vitest"

import type { SandboxInfo, SessionInfo } from "@/lib/api"
import {
  alertedSessions,
  baselineSeen,
  canOpenSessions,
  markSeen,
  navigationOrder,
  neighborSession,
  sandboxLabel,
  sessionsByActivity,
  toSandboxViews,
} from "./model"
import { OWNER_CAN } from "@/test/render"

const now = new Date("2026-12-19T12:00:00Z")
const iso = (msAgo: number) => new Date(now.getTime() - msAgo).toISOString()

const sandboxes: SandboxInfo[] = [
  {
    id: "sbx-web",
    version: "dev",
    can: OWNER_CAN.sandbox,
    sessions: [{ name: "ui-form", createdAt: iso(0), lastActivity: iso(2_000), attached: 1, preview: ["ok"] }],
  },
  {
    id: "sbx-api",
    version: "dev",
    can: OWNER_CAN.sandbox,
    sessions: [
      { name: "testes", createdAt: iso(0), lastActivity: iso(240_000), attached: 0, preview: null },
      { name: "fix-auth", createdAt: iso(0), lastActivity: iso(1_000), attached: 0, preview: [] },
    ],
  },
  { id: "sbx-vazia", version: "dev", can: OWNER_CAN.sandbox, sessions: null },
]

describe("toSandboxViews", () => {
  const views = toSandboxViews(sandboxes, { "sbx-api/fix-auth": iso(60_000) }, now)

  it("ordena sandboxes e sessões por nome", () => {
    expect(views.map((v) => v.id)).toEqual(["sbx-api", "sbx-vazia", "sbx-web"])
    expect(views[0].sessions.map((s) => s.name)).toEqual(["fix-auth", "testes"])
    expect(views[1].sessions).toEqual([])
  })

  it("mostra o assunto das sessões em segundo plano", () => {
    const [sbx] = toSandboxViews(
      [
        {
          id: "sbx-a",
          can: OWNER_CAN.sandbox,
          sessions: [
            {
              name: "bg-e7be4f3b",
              title: "Corrigir testes",
              background: true,
              createdAt: iso(0),
              lastActivity: iso(0),
              attached: 0,
              preview: [],
            },
          ],
        },
      ],
      {},
      now
    )
    expect(sbx.sessions[0]).toMatchObject({ name: "bg-e7be4f3b", label: "Corrigir testes", background: true })
    expect(views[0].sessions[0]).toMatchObject({ label: "fix-auth", background: false })
  })

  it("não traz as sessões de uma sandbox que a pessoa só vê", () => {
    const [sbx] = toSandboxViews([{ ...sandboxes[0], ownerName: "Bia", can: ["sandbox:view"] }], {}, now)
    expect(sbx).toMatchObject({ ownerName: "Bia", sessions: [] })
    expect(canOpenSessions(sbx)).toBe(false)
  })

  it("calcula status, preview e saída não vista", () => {
    const [fixAuth, testes] = views[0].sessions
    expect(fixAuth).toMatchObject({ key: "sbx-api/fix-auth", status: "active", unseen: true })
    expect(testes).toMatchObject({ status: "idle", unseen: false, preview: [] })
  })
})

describe("ordens de exibição e navegação", () => {
  const views = toSandboxViews(sandboxes, {}, now)

  it("visão geral começa pela atividade mais recente", () => {
    expect(sessionsByActivity(views).map((s) => s.name)).toEqual(["fix-auth", "ui-form", "testes"])
  })

  it("navega em ordem circular a partir da sessão atual", () => {
    const order = navigationOrder(views)
    expect(order.map((s) => s.name)).toEqual(["fix-auth", "testes", "ui-form"])
    expect(neighborSession(order, "sbx-api/fix-auth", 1)?.name).toBe("testes")
    expect(neighborSession(order, "sbx-web/ui-form", 1)?.name).toBe("fix-auth")
    expect(neighborSession(order, "sbx-api/fix-auth", -1)?.name).toBe("ui-form")
    expect(neighborSession(order, null, 1)?.name).toBe("fix-auth")
    expect(neighborSession(order, null, -1)?.name).toBe("ui-form")
    expect(neighborSession([], null, 1)).toBeNull()
  })
})

describe("sessões com alerta", () => {
  it("põe antes as que esperam a pessoa, da mais antiga à mais nova", () => {
    const session = (name: string, kind: string | null, msAgo: number) => ({
      name,
      createdAt: iso(0),
      lastActivity: iso(msAgo),
      attached: 0,
      preview: [],
      alert: kind ? { kind, at: iso(msAgo) } : undefined,
    })
    const views = toSandboxViews(
      [
        {
          id: "sbx-a",
          can: OWNER_CAN.sandbox,
          sessions: [
            session("ativa", null, 0),
            session("fim", "done", 90_000),
            session("nova", "plan", 1_000),
            session("velha", "approval", 60_000),
          ],
        },
      ],
      {},
      now
    )
    expect(alertedSessions(views[0].sessions).map((s) => s.name)).toEqual(["velha", "nova", "fim"])
    expect(sessionsByActivity(views).map((s) => s.name)).toEqual(["velha", "nova", "ativa", "fim"])
  })
})

describe("markSeen", () => {
  it("registra o instante sem alterar o mapa original", () => {
    const seen = {}
    const next = markSeen(seen, "sbx-api/fix-auth", now)
    expect(next).toEqual({ "sbx-api/fix-auth": now.toISOString() })
    expect(seen).toEqual({})
  })
})

describe("baselineSeen", () => {
  it("registra a primeira observação das sessões sem referência", () => {
    const next = baselineSeen({ "sbx-api/fix-auth": iso(5) }, sandboxes)
    expect(next).toEqual({
      "sbx-api/fix-auth": iso(5),
      "sbx-api/testes": iso(240_000),
      "sbx-web/ui-form": iso(2_000),
    })
  })

  it("devolve null quando todas as sessões já têm referência", () => {
    const all = baselineSeen({}, sandboxes)!
    expect(baselineSeen(all, sandboxes)).toBeNull()
  })
})

it("identifica a sandbox pelo título, pelo repositório ou pelo ID", () => {
  expect(sandboxLabel({ id: "sbx-1", title: "Login", repoUrl: "https://x/g/api.git" })).toBe("Login")
  expect(sandboxLabel({ id: "sbx-1", repoUrl: "https://x/g/api.git" })).toBe("api")
  expect(sandboxLabel({ id: "sbx-1", repoUrl: "" })).toBe("sbx-1")
})

it("a sugestão marca a sessão, e o que o agente espera vem antes", () => {
  const at = "2026-12-20T11:00:00Z"
  const make = (name: string, suggestions?: number, alert?: { kind: string; at: string }): SessionInfo => ({
    name,
    createdAt: at,
    lastActivity: at,
    attached: 0,
    preview: [],
    suggestions,
    alert,
  })
  const [view] = toSandboxViews(
    [
      {
        id: "sbx",
        can: ["sandbox:open"],
        sessions: [
          make("a", 2),
          make("b", 1, { kind: "question", at }),
          make("c", 1, { kind: "done", at }),
          make("d", 0),
          make("e", 0, { kind: "suggestion", at }), // a sandbox não informa isto
        ],
      } as SandboxInfo,
    ],
    {},
    new Date("2026-12-20T12:00:00Z")
  )
  expect(view.sessions.map((s) => s.alert?.kind)).toEqual([
    "suggestion",
    "question",
    "suggestion",
    undefined,
    undefined,
  ])
  expect(view.sessions[0].alert).toMatchObject({ text: "2 sugestões esperam a sua resposta.", waiting: true })
  expect(view.sessions[2].alert?.text).toBe("Uma sugestão espera a sua resposta.")
  expect(alertedSessions(view.sessions).map((s) => s.name)).toEqual(["b", "a", "c"])
})

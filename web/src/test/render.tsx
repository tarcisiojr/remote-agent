import type { ReactElement, ReactNode } from "react"
import { QueryClient, QueryClientProvider } from "@tanstack/react-query"
import { render } from "@testing-library/react"

import { MeContext } from "@/features/auth/me-context"
import type { Connection, Limits, Me, MyTeam, Policy } from "@/lib/api/types"
import { effectiveRules } from "@/lib/security"

/** Quem usa a plataforma nos testes: uma pessoa comum, sem time. */
export const ANA: Me = {
  id: "ana",
  name: "Ana",
  email: "ana@x.com",
  role: "dev",
  can: ["agents:use", "organization:profile"],
  teams: [],
}

export const TEAM_WEB: MyTeam = { id: "team-web", name: "Web", role: "member", can: ["team:share", "team:view"] }

/** Uma conta de código conectada. */
export const account = (p: Partial<Connection> = {}): Connection => ({
  id: "con-trabalho",
  provider: "gitlab",
  name: "Trabalho",
  baseUrl: "https://gitlab.com",
  username: "ana",
  scopes: [],
  default: true,
  repositories: { all: true, only: [] },
  createdAt: "2026-12-20T12:00:00Z",
  updatedAt: "2026-12-20T12:00:00Z",
  ...p,
})

export const PERSONAL_ACCOUNT = account({
  id: "con-pessoal",
  name: "Pessoal",
  username: "ana-pessoal",
  default: false,
})

/** Todas as ações de quem é dono, por tipo de recurso. */
export const OWNER_CAN = {
  sandbox: [
    "account",
    "activity",
    "cost",
    "delete",
    "editor",
    "web-editor",
    "handoff",
    "keep",
    "network",
    "open",
    "preview",
    "read",
    "record",
    "rename",
    "resume",
    "share",
    "suspend",
    "view",
  ].map((a) => `sandbox:${a}`),
  trigger: ["account", "delete", "edit", "lend", "run", "secret", "variables", "view"].map((a) => `trigger:${a}`),
  task: ["task:follow", "task:view"],
  memory: ["memory:delete", "memory:edit", "memory:view"],
  blueprint: ["blueprint:delete", "blueprint:edit", "blueprint:view"],
}

/** O que a API devolve em `can` para um administrador. */
export const ADMIN_CAN = [
  "access:manage",
  "agents:manage",
  "agents:use",
  "audit:export",
  "audit:read",
  "budgets:manage",
  "chat:manage",
  "images:clean",
  "images:exceptions",
  "images:signing_key",
  "limits:manage",
  "network:manage",
  "organization:manage",
  "organization:profile",
  "organization:profile_edit",
  "retention:manage",
  "teams:create",
  "themes:manage",
  "usage:read",
  "webhooks:manage",
]

type PolicyLimits = Omit<Limits, "notesPerHour" | "eventsPerHour">

/** A política em vigor, toda da organização. */
export function policy(p: Partial<PolicyLimits> = {}): Policy {
  const limits: PolicyLimits = {
    idleSuspend: 4 * 3600,
    doneSuspend: 300,
    doneKeep: 7 * 86_400,
    keepSuspended: 30 * 86_400,
    keepOnMax: 8 * 3600,
    sandboxesPerUser: 5,
    runningPerUser: 0,
    pinnedPerUser: 3,
    agentTokenTTL: 3600,
    printKeep: 7 * 86_400,
    sizes: [
      { name: "Pequeno", cpus: 1, memoryMb: 2048 },
      { name: "Médio", cpus: 2, memoryMb: 4096 },
    ],
    ...p,
  }
  const entries = Object.entries(limits).map(([key, value]) => [key, { value, origin: "organization" }])
  return { ...Object.fromEntries(entries), ...effectiveRules() } as Policy
}

/** Renderiza com um cache de consultas próprio, sem novas tentativas. */
export function renderWithQuery(ui: ReactElement, me: Partial<Me> = {}) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
  // Como wrapper, um rerender mantém o que está em volta, e a tela não é remontada.
  const wrapper = ({ children }: { children: ReactNode }) => (
    <MeContext.Provider value={{ ...ANA, ...me }}>
      <QueryClientProvider client={client}>{children}</QueryClientProvider>
    </MeContext.Provider>
  )
  return { ...render(ui, { wrapper }), client }
}

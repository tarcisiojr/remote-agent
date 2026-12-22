import type { ReactElement } from "react"
import { QueryClient, QueryClientProvider } from "@tanstack/react-query"
import { render } from "@testing-library/react"

import { MeContext } from "@/features/auth/me-context"
import type { Connection, Me, MyTeam } from "@/lib/api/types"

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
  sandbox: ["account", "activity", "delete", "open", "preview", "read", "rename", "resume", "suspend", "view"].map(
    (a) => `sandbox:${a}`
  ),
  trigger: ["account", "delete", "edit", "lend", "run", "secret", "view"].map((a) => `trigger:${a}`),
  task: ["task:follow", "task:view"],
  memory: ["memory:delete", "memory:edit", "memory:view"],
  blueprint: ["blueprint:delete", "blueprint:edit", "blueprint:view"],
}

/** O que a API devolve em `can` para um administrador. */
export const ADMIN_CAN = [
  "access:manage",
  "agents:manage",
  "agents:use",
  "audit:read",
  "limits:manage",
  "network:manage",
  "organization:manage",
  "organization:profile",
  "organization:profile_edit",
  "teams:create",
  "themes:manage",
  "webhooks:manage",
]

/** Renderiza com um cache de consultas próprio, sem novas tentativas. */
export function renderWithQuery(ui: ReactElement, me: Partial<Me> = {}) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
  return render(
    <MeContext.Provider value={{ ...ANA, ...me }}>
      <QueryClientProvider client={client}>{ui}</QueryClientProvider>
    </MeContext.Provider>
  )
}

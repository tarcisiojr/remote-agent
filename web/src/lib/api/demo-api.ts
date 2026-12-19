import { ApiError, type PlatformApi, type SandboxInfo, type SessionInfo } from "./types"

/**
 * API de demonstração, em memória. Permite ver e testar a interface sem Relay
 * (ative com VITE_DEMO=true). Simula atividade nas sessões ao longo do tempo.
 */

interface DemoSession extends SessionInfo {
  script: string[]
  step: number
}

const SCRIPTS: Record<string, string[]> = {
  "fix-auth": [
    "Reading src/auth/token.ts",
    "Editing src/auth/token.ts",
    "Running go test ./internal/auth/...",
    "ok  internal/auth 0.412s",
    "✓ 3 files changed, 42 insertions(+), 7 deletions(-)",
  ],
  testes: ["$ pnpm test", "Test Files  18 passed (18)", "Tests  214 passed (214)", "$"],
  "ui-form": [
    "Creating src/features/billing/invoice-form.tsx",
    "Adding validation with zod",
    "Running pnpm typecheck",
    "TypeScript: no errors",
  ],
  migracao: ["$ make migrate", "applying 0042_add_invoice_status.sql", "done in 1.3s", "$"],
}

function demoSession(name: string, now: number, ageMs: number, idleMs: number): DemoSession {
  const script = SCRIPTS[name] ?? ["$"]
  return {
    name,
    createdAt: new Date(now - ageMs).toISOString(),
    lastActivity: new Date(now - idleMs).toISOString(),
    attached: 0,
    preview: script.slice(0, 2),
    script,
    step: 2,
  }
}

/** Avança o "roteiro" de uma sessão, simulando nova saída. */
export function advanceSession(s: DemoSession, now: number): void {
  s.step = (s.step + 1) % (s.script.length + 1) || 1
  s.preview = s.script.slice(Math.max(0, s.step - 3), s.step)
  s.lastActivity = new Date(now).toISOString()
}

/** Remove os campos internos da simulação antes de devolver a sessão. */
function toPublic(s: DemoSession): SessionInfo {
  return {
    name: s.name,
    createdAt: s.createdAt,
    lastActivity: s.lastActivity,
    attached: s.attached,
    preview: [...(s.preview ?? [])],
  }
}

export interface DemoApiOptions {
  now?: () => number
  /** Probabilidade (0–1) de uma sessão ativa ter nova saída a cada consulta. */
  activityRate?: number
  random?: () => number
}

export function createDemoApi(options: DemoApiOptions = {}): PlatformApi {
  const now = options.now ?? Date.now
  const random = options.random ?? Math.random
  const activityRate = options.activityRate ?? 0.5
  const t0 = now()

  const sandboxes = new Map<string, { info: Omit<SandboxInfo, "sessions">; sessions: DemoSession[] }>([
    [
      "sbx-api",
      {
        info: { id: "sbx-api", version: "dev", connectedAt: new Date(t0 - 3_600_000).toISOString() },
        sessions: [demoSession("fix-auth", t0, 2_400_000, 2_000), demoSession("testes", t0, 5_000_000, 240_000)],
      },
    ],
    [
      "sbx-web",
      {
        info: { id: "sbx-web", version: "dev", connectedAt: new Date(t0 - 1_800_000).toISOString() },
        sessions: [demoSession("ui-form", t0, 900_000, 6_000), demoSession("migracao", t0, 9_000_000, 3_000_000)],
      },
    ],
  ])

  const find = (sandboxId: string) => {
    const sbx = sandboxes.get(sandboxId)
    if (!sbx) {
      throw new ApiError(404, "sandbox_not_found", "Sandbox não conectada.")
    }
    return sbx
  }

  return {
    async listSandboxes() {
      const t = now()
      return [...sandboxes.values()].map(({ info, sessions }) => {
        for (const s of sessions) {
          // Só as sessões que já estavam ativas continuam produzindo saída.
          if (t - Date.parse(s.lastActivity) < 60_000 && random() < activityRate) {
            advanceSession(s, t)
          }
        }
        return {
          ...info,
          sessions: sessions.map(toPublic),
        }
      })
    },
    async createSession(sandboxId, name) {
      const sbx = find(sandboxId)
      const finalName = name || `s${sbx.sessions.length + 1}`
      if (sbx.sessions.some((s) => s.name === finalName)) {
        throw new ApiError(409, "session_exists", `Já existe uma sessão "${finalName}".`)
      }
      const t = now()
      sbx.sessions.push({ ...demoSession(finalName, t, 0, 0), preview: ["$ claude"], script: ["$ claude", "╭ Claude Code", "> "] })
      return { name: finalName }
    },
    async killSession(sandboxId, name) {
      const sbx = find(sandboxId)
      sbx.sessions = sbx.sessions.filter((s) => s.name !== name)
    },
    async uploadAttachment(sandboxId, file) {
      find(sandboxId)
      return { path: `/home/dev/.remote-agents/anexos/${file.name}` }
    },
  }
}

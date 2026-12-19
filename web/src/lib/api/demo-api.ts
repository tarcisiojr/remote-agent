import {
  ApiError,
  type Blueprint,
  type PlatformApi,
  type SandboxInfo,
  type SandboxState,
  type SessionInfo,
} from "./types"

/**
 * API de demonstração, em memória. Permite ver e testar a interface sem
 * backend (ative com VITE_DEMO=true). Simula atividade e o ciclo de vida.
 */

interface DemoSession extends SessionInfo {
  script: string[]
  step: number
}

interface DemoSandbox {
  id: string
  blueprint: string
  repoUrl: string
  branch: string
  state: SandboxState
  sessions: DemoSession[]
}

const SCRIPTS: Record<string, string[]> = {
  "fix-auth": [
    "Reading src/auth/token.ts",
    "Editing src/auth/token.ts",
    "Running go test ./internal/auth/...",
    "ok  internal/auth 0.412s",
    "3 files changed, 42 insertions(+), 7 deletions(-)",
  ],
  testes: ["$ pnpm test", "Test Files  18 passed (18)", "Tests  214 passed (214)", "$ git status"],
  "ui-form": [
    "Creating src/features/billing/invoice-form.tsx",
    "Adding validation with zod",
    "Running pnpm typecheck",
    "TypeScript: no errors",
  ],
  migracao: ["$ make migrate", "applying 0042_add_invoice_status.sql", "done in 1.3s", "$ git log -1"],
}

export const DEMO_BLUEPRINTS: Blueprint[] = [
  {
    id: "linux-claude",
    name: "Linux + Claude Code",
    description: "Debian com git, tmux e Claude Code.",
    sessionInit: "claude",
    memoryMb: 2048,
    source: "builtin",
  },
  {
    id: "linux-shell",
    name: "Linux (shell)",
    description: "Mesmo ambiente, sessões só com o shell.",
    sessionInit: "",
    memoryMb: 1024,
    source: "builtin",
  },
]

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

function toInfo(sbx: DemoSandbox): SandboxInfo {
  const running = sbx.state === "running"
  return {
    id: sbx.id,
    version: "dev",
    blueprint: sbx.blueprint,
    repoUrl: sbx.repoUrl,
    branch: sbx.branch,
    state: sbx.state,
    connected: running,
    ownerName: "Dev Demonstração",
    sessions: running ? sbx.sessions.map(toPublic) : [],
  }
}

/** Transições automáticas da simulação: estados intermediários terminam no próximo ciclo. */
const SETTLE: Partial<Record<SandboxState, SandboxState>> = {
  provisioning: "running",
  resuming: "running",
  suspending: "suspended",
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
  let counter = 0

  const sandboxes = new Map<string, DemoSandbox>([
    [
      "sbx-api",
      {
        id: "sbx-api",
        blueprint: "linux-claude",
        repoUrl: "https://gitlab.com/empresa/api.git",
        branch: "main",
        state: "running",
        sessions: [demoSession("fix-auth", t0, 2_400_000, 2_000), demoSession("testes", t0, 5_000_000, 240_000)],
      },
    ],
    [
      "sbx-web",
      {
        id: "sbx-web",
        blueprint: "linux-claude",
        repoUrl: "https://gitlab.com/empresa/web.git",
        branch: "main",
        state: "running",
        sessions: [demoSession("ui-form", t0, 900_000, 6_000), demoSession("migracao", t0, 9_000_000, 3_000_000)],
      },
    ],
  ])

  const find = (id: string) => {
    const sbx = sandboxes.get(id)
    if (!sbx) {
      throw new ApiError(404, "not_found", "Sandbox não encontrada.")
    }
    return sbx
  }

  const transition = (id: string, from: SandboxState[], to: SandboxState) => {
    const sbx = find(id)
    if (!from.includes(sbx.state)) {
      throw new ApiError(409, "invalid_state", `A sandbox está ${sbx.state}.`)
    }
    sbx.state = to
    return toInfo(sbx)
  }

  return {
    async me() {
      return { id: "demo", email: "demo@localhost", name: "Dev Demonstração", role: "admin" }
    },
    async logout() {
      return { logoutUrl: "" }
    },
    async listBlueprints() {
      return DEMO_BLUEPRINTS
    },
    async listSandboxes() {
      const t = now()
      return [...sandboxes.values()].map((sbx) => {
        const settled = SETTLE[sbx.state]
        if (settled) {
          sbx.state = settled
        }
        for (const s of sbx.sessions) {
          // Só as sessões que já estavam ativas continuam produzindo saída.
          if (t - Date.parse(s.lastActivity) < 60_000 && random() < activityRate) {
            advanceSession(s, t)
          }
        }
        return toInfo(sbx)
      })
    },
    async createSandbox(req) {
      if (!DEMO_BLUEPRINTS.some((b) => b.id === req.blueprint)) {
        throw new ApiError(400, "invalid_request", "Blueprint inexistente.")
      }
      counter += 1
      const id = `sbx-demo${counter}`
      sandboxes.set(id, {
        id,
        blueprint: req.blueprint,
        repoUrl: req.repoUrl ?? "",
        branch: req.branch ?? "",
        state: "provisioning",
        sessions: [],
      })
      return toInfo(find(id))
    },
    async suspendSandbox(id) {
      return transition(id, ["running"], "suspending")
    },
    async resumeSandbox(id) {
      return transition(id, ["suspended", "failed"], "resuming")
    },
    async deleteSandbox(id) {
      find(id)
      sandboxes.delete(id)
    },
    async createSession(sandboxId, name) {
      const sbx = find(sandboxId)
      const finalName = name || `s${sbx.sessions.length + 1}`
      if (sbx.sessions.some((s) => s.name === finalName)) {
        throw new ApiError(409, "session_exists", `Já existe uma sessão "${finalName}".`)
      }
      const t = now()
      sbx.sessions.push({
        ...demoSession(finalName, t, 0, 0),
        preview: ["$ claude"],
        script: ["$ claude", "Claude Code", "> "],
      })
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

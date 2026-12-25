import {
  ApiError,
  type ChatChannel,
  type ChatServiceId,
  type Access,
  type ApiToken,
  type ApiTokenPolicy,
  type Directory,
  type LoginGroups,
  type AgentLogin,
  type LoginPlace,
  type LoginTime,
  type BoardChoice,
  type Blueprint,
  type BlueprintProposal,
  type BlueprintRun,
  type BlueprintUpkeep,
  type CodeApp,
  type Connection,
  type ConnectionMatch,
  type BlueprintVersion,
  type ImageCleanup,
  type ImageException,
  type Memory,
  type BlueprintNetwork,
  type NetworkBlock,
  type NetworkGrant,
  type NetworkHost,
  type NetworkRequest,
  type SandboxBlock,
  type OrgTheme,
  type ProfilePolicy,
  type RepoImpact,
  type RepoRule,
  type RepoRuleChange,
  type PlatformApi,
  type PlaybookChoice,
  type Policy,
  type SandboxInfo,
  type HandoffOffer,
  type ReceivedHandoff,
  type SandboxBrief,
  type SandboxPrompt,
  type SessionShare,
  type Suggestion,
  type SandboxLoss,
  type SandboxState,
  type SessionInfo,
  type Agent,
  type AgentInput,
  type AgentPrompt,
  type AgentSettings,
  type Lifecycle,
  type Schedule,
  type MyTeam,
  type Organization,
  type Task,
  type Team,
  type TeamAccount,
  type TeamAccounts,
  type TeamMember,
  type TokenReport,
  type Trigger,
  type TriggerPlaybook,
  type VariableChoice,
  type Webhook,
  type WebhookDelivery,
  type WebhookPolicy,
  SSO_PROVIDER,
} from "./types"
import {
  DEMO_DEFAULT_LIMITS,
  DEMO_LIMITS,
  demoEffect,
  demoIsOn,
  type DemoKeeping,
  demoLifecycle,
  demoPolicy,
  demoUsage,
} from "./demo-lifecycle"
import { reaches } from "../network-hosts"
import { demoEditor } from "./demo-editor"
import { demoWebEditor } from "./demo-web-editor"
import { demoCheck, demoFindings } from "./demo-images"
import { demoQueue } from "./demo-queue"
import { demoSplits } from "./demo-splits"
import { demoReviews } from "./demo-reviews"
import { demoPolicyFile } from "./demo-policy-file"
import { fillPlaybook } from "../playbooks"
import { demoProfiles } from "./demo-profiles"
import { demoVariables } from "./demo-variables"
import { commandersOf } from "../commanders"
import { demoPrints, demoPrintTargets, demoPrintUrl } from "./demo-prints"
import { demoBudgets, nextMonth } from "./demo-budgets"
import { demoRecordings } from "./demo-recordings"
import { demoRetention } from "./demo-retention"
import { effectiveRules } from "../security"
import { effectiveSharing, withPreview } from "../sharing"
import { ALL_REPOS, covers, repoName, sameRule } from "../repo-rule"
import { hostOf, repoProvider, SCM } from "../scm"
import { isTool, type TriggerSource } from "../trigger-source"

/**
 * API de demonstração, em memória. Permite ver e testar a interface sem
 * backend (ative com VITE_DEMO=true). Simula atividade e o ciclo de vida.
 */

/** O que as contas de demonstração alcançam em qualquer servidor. */
const DEMO_REPOS = [
  "empresa/api",
  "empresa/web",
  "empresa/relatorios",
  "empresa/plataforma/infra",
  "empresa/plataforma/observabilidade",
  "empresa-interno/folha",
  "dev-demonstracao/anotacoes",
  ...Array.from({ length: 12 }, (_, i) => `empresa/servicos/servico-${String(i + 1).padStart(2, "0")}`),
]
const DEMO_REPO_PAGE = 10

interface DemoSession extends SessionInfo {
  script: string[]
  step: number
}

interface DemoSandbox extends DemoKeeping {
  id: string
  title?: string
  blueprint: string
  repoUrl: string
  branch: string
  saveWip?: boolean
  connectionId?: string
  state: SandboxState
  lastError?: string
  loss?: SandboxLoss
  sessions: DemoSession[]
  ports?: number[]
  teamId?: string
  originTeam?: string
  accountTeam?: string
  /** O que ela recebe das variáveis da pessoa, se é de uma tarefa. */
  taskVariables?: { choice: VariableChoice; freed: string[] }
  /** Só nas de outra pessoa. */
  owner?: { id: string; name: string }
}

const verbs = (kind: string, list: string) => list.split(" ").map((v) => `${kind}:${v}`)
const SANDBOX_CAN = verbs(
  "sandbox",
  "account activity cost delete editor handoff keep lend network open preview record rename resume share suspend variables variables_free view web-editor"
)
/** Os quadros de qualquer repositório na demonstração. */
const demoBoards = (repoUrl: string): BoardChoice[] => {
  const columns = ["Ideias", "Fila", "Fazendo", "Aguardando", "Em revisão", "Pronto"].map((name) => ({
    id: name,
    name,
  }))
  return [
    {
      id: "7",
      name: "Sprint",
      url: `${repoUrl}/-/boards/7`,
      columns,
      suggested: { queue: "Fila", working: "Fazendo", waiting: "Aguardando", review: "Em revisão", done: "Pronto" },
    },
    {
      id: "9",
      name: "Suporte",
      url: `${repoUrl}/-/boards/9`,
      columns: columns.slice(0, 3),
      suggested: { queue: "Fila" },
    },
  ]
}
const TRIGGER_CAN = verbs("trigger", "delete edit lend run secret variables view")
const MEMORY_CAN = verbs("memory", "delete edit view")
const TEAM_CAN = verbs(
  "team",
  "accounts accounts_manage accounts_use edit members network network_request profile profile_edit share usage variables variables_manage view webhooks"
)
const WEBHOOK_CAN = verbs("webhook", "delete edit view")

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

/** Quanto um teste simulado dura, para dar tempo de vê-lo e de cancelar. */
export const DEMO_TEST_MS = 6000
const DEMO_FAILURE = {
  error: "`npm test` terminou com o código 1",
  log: "$ npm test\n\nError: Cannot find module 'vite'",
}
const NO_UPKEEP: BlueprintUpkeep = {
  test: false,
  refresh: false,
  onFix: false,
  workspace: false,
  refreshable: false,
  saved: false,
  checks: [],
  editable: true,
}
/** Domingo, às 3h: a demonstração não calcula outros horários. */
function nextSunday(from: number): string {
  const at = new Date(from)
  at.setDate(at.getDate() + (7 - at.getDay()))
  at.setHours(3, 0, 0, 0)
  return at.toISOString()
}
const demoSite = (check: string) => ({
  devcontainer:
    JSON.stringify({ name: "Site com testes", customizations: { "remote-agents": { checks: [check] } } }, null, 2) +
    "\n",
  dockerfile: "",
})
function checksOf(devcontainer = "{}"): string[] {
  try {
    const file = JSON.parse(devcontainer) as { customizations?: Record<string, { checks?: string[] }> }
    return file.customizations?.["remote-agents"]?.checks ?? []
  } catch {
    return [] // com comentários, que a demonstração não lê
  }
}

export const DEMO_BLUEPRINTS: Blueprint[] = [
  {
    id: "linux-claude",
    name: "Linux + Claude Code",
    description: "Debian com git, tmux e Claude Code.",
    sessionInit: "claude",
    memoryMb: 2048,
    source: "builtin",
    can: ["blueprint:edit", "blueprint:view"],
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
    alert: s.alert,
    mode: s.mode ?? "assisted",
    suggestions: s.suggestions,
    recording: s.recording,
    input: s.input ?? (s.alert && s.alert.kind !== "done" ? "waiting" : "ready"),
  }
}

function toInfo(sbx: DemoSandbox, lifecycle: Lifecycle): SandboxInfo {
  const running = sbx.state === "running"
  return {
    id: sbx.id,
    title: sbx.title,
    version: "dev",
    blueprint: sbx.blueprint,
    repoUrl: sbx.repoUrl,
    branch: sbx.branch,
    saveWip: sbx.saveWip,
    connectionId: sbx.connectionId,
    state: sbx.state,
    lastError: sbx.lastError,
    loss: sbx.state === "failed" ? sbx.loss : undefined,
    connected: running,
    ownerId: sbx.owner?.id ?? "demo",
    ownerName: sbx.owner?.name ?? "Dev Demonstração",
    teamId: sbx.teamId,
    originTeam: sbx.originTeam,
    accountTeam: sbx.accountTeam,
    can: sbx.owner ? ["sandbox:activity", "sandbox:delete", "sandbox:suspend", "sandbox:view"] : SANDBOX_CAN,
    sessions: running ? sbx.sessions.map(toPublic) : [],
    ports: running ? (sbx.ports ?? []) : [],
    size: sbx.size,
    pinned: sbx.pinned,
    lifecycle,
  }
}

/** Transições automáticas da simulação: estados intermediários terminam no próximo ciclo. */
/** Tokens da demonstração: o do GitHub é fine-grained, sem o que não dá para conferir. */
const demoGitLabToken: TokenReport = {
  kind: "pessoal",
  permissions: (["contents", "merge_requests", "issues", "boards"] as const).map((key) => ({
    key,
    state: "granted",
    detail: "Escopo api.",
  })),
}

const demoGitHubToken: TokenReport = {
  kind: "fine-grained",
  permissions: [
    { key: "contents", state: "granted", detail: "Leitura e escrita em empresa/api." },
    { key: "merge_requests", state: "granted", detail: "Leitura e escrita em empresa/api." },
    { key: "issues", state: "missing", detail: "Falta leitura e escrita em empresa/api." },
    {
      key: "boards",
      state: "unknown",
      detail:
        "Com token fine-grained, o agente só move cartões em projetos de organização, com a permissão Projects da organização. Para projetos da sua conta pessoal, use um token clássico com o escopo project.",
    },
    {
      key: "workflows",
      state: "unknown",
      detail:
        "Para o agente mudar arquivos em .github/workflows, o token precisa da permissão Workflows. Ela não pode ser conferida sem uso.",
    },
    { key: "actions", state: "granted", detail: "Leitura em empresa/api." },
  ],
}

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
  let prints = demoPrints("sbx-api", t0)

  const sandboxes = new Map<string, DemoSandbox>([
    [
      "sbx-api",
      {
        id: "sbx-api",
        title: "Login falha com senha expirada",
        blueprint: "linux-claude",
        teamId: "team-pagamentos",
        repoUrl: "https://gitlab.com/empresa/api.git",
        branch: "main",
        state: "running",
        sessions: [
          { ...demoSession("fix-auth", t0, 2_400_000, 2_000), mode: "autonomous" },
          demoSession("testes", t0, 5_000_000, 240_000),
        ],
        ports: [5173, 8090],
        taskVariables: { choice: { mode: "none" }, freed: [] },
      },
    ],
    [
      "sbx-web",
      {
        id: "sbx-web",
        blueprint: "linux-claude",
        repoUrl: "https://github.com/empresa/web.git",
        branch: "main",
        state: "running",
        sessions: [
          demoSession("ui-form", t0, 900_000, 6_000),
          {
            ...demoSession("migracao", t0, 9_000_000, 3_000_000),
            alert: {
              kind: "question",
              text: "Posso apagar a coluna antiga?",
              at: new Date(t0 - 3_000_000).toISOString(),
            },
          },
        ],
      },
    ],
    [
      "sbx-antiga",
      {
        id: "sbx-antiga",
        title: "Testar a fila nova",
        blueprint: "linux-claude",
        repoUrl: "https://gitlab.com/empresa/filas.git",
        branch: "main",
        state: "suspended",
        size: "Grande",
        suspendedAt: t0 - 26 * 86_400_000,
        sessions: [],
      },
    ],
    [
      "sbx-importacao",
      {
        id: "sbx-importacao",
        title: "Importar notas fiscais",
        blueprint: "linux-claude",
        repoUrl: "https://gitlab.com/empresa/notas.git",
        branch: "main",
        state: "failed",
        loss: "container",
        lastError:
          "O ambiente desta sandbox foi removido por fora da plataforma. O código e as conversas ficam guardados à parte: retome-a para recriar o ambiente.",
        sessions: [],
      },
    ],
    [
      "sbx-relatorio",
      {
        id: "sbx-relatorio",
        title: "Relatório mensal em CSV",
        blueprint: "linux-claude",
        repoUrl: "https://gitlab.com/empresa/relatorios.git",
        branch: "main",
        state: "running",
        sessions: [],
        teamId: "team-pagamentos",
        owner: { id: "bia", name: "Bia Campos" },
      },
    ],
  ])
  let organization: Organization = {
    name: "Acme",
    policy: {
      maintainersEdit: false,
      teamAccounts: true,
      git: { protectDefault: "tasks", protected: ["release/*"] },
      sandbox: { editor: true, webEditor: true },
    },
  }
  const teams = new Map<string, { team: Omit<Team, "members" | "can">; members: TeamMember[] }>([
    [
      "team-pagamentos",
      {
        team: {
          id: "team-pagamentos",
          name: "Pagamentos",
          policy: { maintainersEdit: true, git: { protectDefault: "all" } },
        },
        members: [
          {
            userId: "bia",
            name: "Bia Campos",
            email: "bia@example.com",
            role: "maintainer",
            fromGroup: true,
            fixed: true,
            via: ["Pagamentos: cuidam"],
          },
          { userId: "demo", name: "Dev Demonstração", email: "demo@localhost", role: "member" },
        ],
      },
    ],
  ])
  const findTeam = (id: string) => {
    const t = teams.get(id)
    if (!t) {
      throw new ApiError(404, "not_found", "Time não encontrado.")
    }
    return t
  }
  const toTeam = ({ team, members }: ReturnType<typeof findTeam>): Team => ({
    ...structuredClone(team),
    members: members.length,
    can: TEAM_CAN,
  })
  const myTeams = (): MyTeam[] =>
    [...teams.values()].flatMap(({ team, members }) => {
      const me = members.find((m) => m.userId === "demo")
      return me ? [{ id: team.id, name: team.name, role: me.role, can: TEAM_CAN }] : []
    })

  // Convites que a pessoa fez, por sessão. Quem é convidado entra logo em seguida.
  const shares = new Map<string, (SessionShare & { since: number })[]>()
  const sessionShares = (sandboxId: string, session: string) => {
    const valid = (shares.get(`${sandboxId}/${session}`) ?? []).filter((s) => Date.parse(s.expiresAt) > now())
    shares.set(`${sandboxId}/${session}`, valid)
    return valid
  }
  // As sugestões da demonstração: quem recebe um convite para sugerir manda uma logo
  // que entra, e a dona da sessão que a pessoa acompanha aceita as dela.
  const suggestions: (Suggestion & { shareId: string })[] = []
  const sentence = (name: string, text: string) => `Sugestão de ${name}: ${text.trim().replace(/\s+/g, " ")}`
  const addSuggestion = (shareId: string, name: string, text: string) => {
    counter += 1
    const made: (typeof suggestions)[number] = {
      id: `sugdemo${counter}`,
      shareId,
      name,
      text: sentence(name, text),
      digest: `digest${counter}`,
      state: "pending",
      createdAt: new Date(now()).toISOString(),
      expiresAt: new Date(now() + 30 * 60_000).toISOString(),
    }
    suggestions.push(made)
    return made
  }
  const answerSuggestion = (id: string, to: Pick<Suggestion, "state" | "delivery">) => {
    const found = suggestions.find((s) => s.id === id && s.state === "pending")
    if (!found) {
      throw new ApiError(409, "suggestion_answered", "esta sugestão já foi respondida")
    }
    return Object.assign(found, to, { answeredAt: new Date(now()).toISOString() })
  }
  const toSuggestion = (s: Suggestion & { shareId?: string }): Suggestion => {
    const copy = { ...s }
    delete copy.shareId
    return copy
  }
  /** As que esperam a pessoa numa sessão dela. */
  const pendingSuggestions = (sandboxId: string, session: string) => {
    const list = sessionShares(sandboxId, session).filter((s) => s.level === "suggest")
    for (const share of list) {
      if (now() - share.since > 6_000 && !suggestions.some((s) => s.shareId === share.id)) {
        addSuggestion(
          share.id,
          share.name,
          "rode os testes de integração antes de abrir o MR e confira o caso do token vencido"
        )
      }
    }
    return suggestions
      .filter((s) => s.state === "pending" && list.some((share) => share.id === s.shareId))
      .map(toSuggestion)
  }
  // O trabalho que a pessoa ofereceu, por sandbox, o que ofereceram a ela e o resumo
  // das que nasceram assim.
  const handoffs = new Map<string, HandoffOffer>()
  const briefs = new Map<string, SandboxBrief>()
  let offered: ReceivedHandoff[] = [
    {
      id: "hof-demo",
      ownerName: "Bia Campos",
      title: "Exportar o relatório em planilha",
      repoUrl: "https://gitlab.com/empresa/relatorios.git",
      branch: "feat/planilha",
      commit: "9c1d7e2ab4f05c6d8e9f0a1b2c3d4e5f60718293",
      summary:
        "Exportar o relatório em planilha\n\nFeito:\n- Gera o arquivo com as colunas do CSV\n- Testes da ordem das colunas\n\nFalta:\n- Formatar as datas no fuso da pessoa\n- Trocar o botão da tela de relatórios",
      createdAt: new Date(t0 - 3_600_000).toISOString(),
      expiresAt: new Date(t0 + 6 * 86_400_000).toISOString(),
      teams: ["team-pagamentos"],
    },
  ]
  const takeOffer = (id: string) => {
    const found = offered.find((h) => h.id === id)
    if (!found) throw new ApiError(404, "not_found", "não encontrado")
    return found
  }
  const sharingPolicyOf = (sbx: DemoSandbox) =>
    withPreview(
      effectiveSharing(organization.policy.sharing, sbx.teamId ? findTeam(sbx.teamId).team.policy.sharing : undefined),
      { value: organization.policy.sandbox?.preview !== false, origin: "organization" }
    )
  // Como o servidor: sem usar a interface, o dono perde quem está no controle.
  let ownerSeen = 0
  const ownerIdle = () => effectiveSharing(organization.policy.sharing).driveIdleSeconds.value * 1000
  const toShare = ({ since, control, ...share }: SessionShare & { since: number }): SessionShare => ({
    ...share,
    watching: now() - since > 3_000,
    ...(control &&
      Date.parse(control.expiresAt) > now() &&
      ownerSeen + ownerIdle() > now() && {
        control: {
          ...control,
          connected: true,
          idleIn: Math.max(0, Math.floor((ownerSeen + ownerIdle() - now()) / 1000)),
        },
      }),
  })
  const shareOf = (sandboxId: string, shareId: string) => {
    const found = [...shares].flatMap(([key, list]) => (key.startsWith(`${sandboxId}/`) ? list : []))
    return found.find((s) => s.id === shareId)
  }
  // Na sessão que a pessoa acompanha, a dona dá o controle por um tempo.
  let demoControl: string | undefined = new Date(t0 + 15 * 60_000).toISOString()

  let connections: TeamAccount[] = [
    {
      id: "con-robo",
      teamId: "team-pagamentos",
      createdBy: "Bia Campos",
      provider: "gitlab",
      name: "Robô de Pagamentos",
      baseUrl: "https://gitlab.com",
      username: "acme-pagamentos-bot",
      scopes: [],
      default: true,
      repositories: { all: false, only: ["gitlab.com/acme/pagamentos"] },
      createdAt: new Date(now() - 9 * 86_400_000).toISOString(),
      updatedAt: new Date(now() - 9 * 86_400_000).toISOString(),
    },
  ]
  let codeApps: CodeApp[] = []
  // Onde o App da demonstração está instalado e o que a pessoa administra lá.
  const installations = [
    { id: 101, account: "acme", suspended: false, repos: ["acme/api", "acme/pagamentos", "acme/site"] },
    { id: 102, account: "acme-antiga", suspended: true, repos: [] },
  ]
  const installed = (appId: string, installationId: number) => {
    const app = codeApps.find((a) => a.id === appId && a.hasKey)
    if (!app) throw new ApiError(422, "invalid_input", "a aplicação escolhida não existe mais")
    const place = installations.find((i) => i.id === installationId && !i.suspended)
    if (!place) throw new ApiError(422, "invalid_input", "Escolha uma instalação que você alcança.")
    return { app, place }
  }
  const appAt = (c: Pick<Connection, "provider" | "baseUrl">) =>
    codeApps.find((a) => a.provider === c.provider && a.baseUrl === c.baseUrl)
  const byApp = (c: Connection) => c.auth === "oauth" || c.auth === "installation"
  let organizationRepos = ALL_REPOS
  const teamRepos = new Map<string, RepoRule>()
  const teamRule = (id: string) => teamRepos.get(id) ?? ALL_REPOS
  const allowsRepo = (rule: RepoRule, repoUrl: string) =>
    rule.all || rule.only.some((entry) => covers(entry, repoName(repoUrl)))
  /** Quem recusa o repositório, na ordem do servidor; vazio, ninguém. */
  const blockedBy = (repoUrl: string, teamId = "", connectionId = ""): string => {
    const name = repoName(repoUrl)
    if (!repoUrl) return ""
    if (!allowsRepo(organizationRepos, repoUrl)) {
      return `a organização não deixa os agentes trabalharem em ${name}; quem administra a plataforma pode liberá-lo`
    }
    if (teamId && !allowsRepo(teamRule(teamId), repoUrl)) {
      return `o time não deixa os agentes trabalharem em ${name}; quem administra a plataforma pode liberá-lo`
    }
    const match = matchConnection(repoUrl, teamId)
    const c = connections.find((c) => c.id === (connectionId || match.connectionId))
    if (c ? !allowsRepo(c.repositories, repoUrl) : match.reason === "repository_not_allowed") {
      return `a conta de código não está liberada para ${name}; quem é dono dela pode liberá-lo em Configurações, em Contas de código`
    }
    return ""
  }
  const checkRepo = (repoUrl: string | undefined, teamId?: string, connectionId?: string) => {
    const why = blockedBy(repoUrl ?? "", teamId, connectionId)
    if (why) throw new ApiError(403, "repository_not_allowed", why)
  }
  const changeRule = (now: RepoRule, { previous, all, only }: RepoRuleChange): RepoRule => {
    if (!sameRule(now, previous)) {
      throw new ApiError(
        409,
        "conflict",
        "a lista de repositórios mudou desde que você a abriu; confira como ela está e mude de novo"
      )
    }
    return structuredClone({ all, only })
  }
  /** Quanto pararia ao trocar uma lista pela outra. */
  const impactOf = (from: RepoRule, to: RepoRule, inScope: (r: { teamId?: string }) => boolean): RepoImpact => {
    const stops = (r: { repoUrl: string; teamId?: string }) =>
      r.repoUrl !== "" && inScope(r) && allowsRepo(from, r.repoUrl) && !allowsRepo(to, r.repoUrl)
    return {
      sandboxes: [...sandboxes.values()].filter(stops).length,
      triggers: triggers.filter(stops).length,
      schedules: schedules.filter(stops).length,
    }
  }
  let googleChat = false
  const chatChannels: ChatChannel[] = (["slack", "google-chat"] as const).map((service) => ({
    service,
    name: service === "slack" ? "Slack" : "Google Chat",
    configured: false,
    enabled: false,
    endpoint: `https://agentes.example.com/api/hooks/chat/${service}`,
    people: 0,
  }))
  Object.assign(chatChannels[0], {
    configured: true,
    enabled: true,
    app: "agentes (Acme)",
    people: 1,
    receivedAt: new Date(now() - 4 * 60_000).toISOString(),
    sentAt: new Date(now() - 3 * 60_000).toISOString(),
  })
  const chatLinks = new Map<ChatServiceId, string>()
  const dropAccess = () => {
    apiTokens = apiTokens.filter((t) => t.ownerId !== "demo")
    chatLinks.clear()
  }
  const chatChannel = (service: ChatServiceId) => chatChannels.find((c) => c.service === service)!
  /** As da pessoa ou, com `teamId`, as do time. */
  const connectionsAt = (repoUrl: string, teamId?: string) =>
    connections.filter((c) => c.teamId === (teamId || undefined) && hostOf(c.baseUrl) === hostOf(repoUrl))
  const teamAccountRules = (teamId: string): TeamAccounts["rules"] => {
    const enabled = !!organization.policy.teamAccounts && !findTeam(teamId).team.policy.noTeamAccounts
    return { enabled, anyRepo: enabled && !!organization.policy.teamAccountsAnyRepo }
  }
  const findConnection = (id: string) => {
    const c = connections.find((c) => c.id === id)
    if (!c) throw new ApiError(404, "not_found", "Conta não encontrada.")
    return c
  }
  /** Versão curta da escolha do servidor: o alcance e, sem ele, a padrão ou a única. */
  const matchConnection = (
    repoUrl: string,
    teamId = "",
    { unattended = false, existing = false } = {}
  ): ConnectionMatch => {
    const mine = connectionsAt(repoUrl)
    const robots =
      teamId && teamAccountRules(teamId).enabled
        ? connectionsAt(repoUrl, teamId).filter((c) => allowsRepo(c.repositories, repoUrl))
        : []
    // Num gatilho ou agendamento novo a do time vence; no resto, a da pessoa.
    const robotFirst = unattended && !existing && robots.length > 0
    const candidates = mine.length > 0 && !robotFirst ? mine : unattended && existing ? [] : robots
    const path = `${new URL(repoUrl).pathname.slice(1).toLowerCase()}/`
    const free = candidates.filter((c) => allowsRepo(c.repositories, repoUrl))
    const chosen =
      free.find((c) => c.scopes.some((s) => path.startsWith(`${s.toLowerCase()}/`))) ??
      (free.length === 1 ? free[0] : free.find((c) => c.default))
    return {
      connectionId: chosen?.id ?? "",
      reason: chosen
        ? ""
        : free.length > 0
          ? "connection_ambiguous"
          : candidates.length > 0
            ? "repository_not_allowed"
            : "not_connected",
      blocked: "",
      candidates: [...mine, ...robots],
    }
  }
  const bindConnection = (id: string | undefined, repoUrl: string | undefined, teamId = "", use = {}) => {
    if (!repoUrl) return undefined
    const match = matchConnection(repoUrl, teamId, use)
    if (!id && match.reason === "connection_ambiguous") {
      throw new ApiError(409, "connection_ambiguous", "Mais de uma conta serve a este repositório: escolha uma.")
    }
    return id || match.connectionId
  }
  type Unattended = Pick<Trigger, "repoUrl" | "teamId" | "connectionId"> & { allowedUsers?: string[] }
  /** Quem comanda o que age com a conta do time; sem ela, nada. */
  const commandersIn = ({ repoUrl, connectionId, allowedUsers = [] }: Unattended) => {
    const robot = connections.find((c) => c.id === connectionId && c.teamId)
    if (!robot) return undefined
    const names = (teamId?: string) => connectionsAt(repoUrl, teamId).map((c) => c.username)
    return { robot, ...commandersOf(names(), names(robot.teamId), allowedUsers) }
  }
  const NOBODY =
    "ninguém pode comandar o agente: a conta do time não comanda, e o dono do gatilho não tem uma conta pessoal neste servidor; ele pode conectar a dele em Configurações ou liberar o usuário de alguém"
  const checkCommanders = (t: Unattended) => {
    if (commandersIn(t)?.users.length === 0) throw new ApiError(412, "connection_without_commander", NOBODY)
  }
  const triggerState = (t: Unattended & { provider?: TriggerSource }) => {
    const who = commandersIn(t)
    const nobody = who?.users.length === 0 && t.provider && !isTool(t.provider)
    return {
      blocked: blockedBy(t.repoUrl, t.teamId, t.connectionId) || (nobody ? NOBODY : ""),
      ...(who && { teamAccount: who.robot.username }),
      ...(who && t.provider && !isTool(t.provider) && { commanders: who.users, ignoredUsers: who.ignored }),
    }
  }
  const checkToken = (provider: Connection["provider"], token: string) => {
    if (!(provider === "gitlab" ? /^glpat-/ : /^(github_pat_|ghp_)/).test(token)) {
      const name = SCM[provider].name
      throw new ApiError(422, `${provider}_rejected`, `O ${name} recusou o token.`)
    }
  }
  const blueprints: Blueprint[] = [
    ...DEMO_BLUEPRINTS,
    {
      id: "snap-demoapi",
      name: "API pronta",
      description: "Dependências instaladas e banco de testes configurado.",
      sessionInit: "claude",
      memoryMb: 4096,
      source: "snapshot",
      private: true,
      repo: "gitlab.com/empresa/api",
      can: verbs("blueprint", "delete edit view"),
    },
    {
      id: "bp-demosite",
      name: "Site com testes",
      description: "Cada versão é testada antes de valer.",
      sessionInit: "claude",
      memoryMb: 4096,
      source: "snapshot",
      can: verbs("blueprint", "delete edit view"),
    },
  ]
  const demoVersion = (version: number, lodash: string, daysAgo: number): BlueprintVersion => ({
    version,
    devcontainer: JSON.stringify({ name: "API pronta", build: { dockerfile: "Dockerfile" } }, null, 2) + "\n",
    dockerfile: `FROM remote-agents/sandbox:demo\nRUN npm install -g lodash@${lodash}\nUSER dev\n`,
    status: "ready",
    author: "Demonstração",
    createdAt: new Date(t0 - daysAgo * 86_400_000).toISOString(),
  })
  const versions = new Map<string, BlueprintVersion[]>([
    ["snap-demoapi", [demoVersion(2, "4.17.4", 1), demoVersion(1, "4.17.21", 9)]],
    [
      "bp-demosite",
      [
        { ...demoVersion(2, "", 1), ...demoSite("npm test"), status: "rejected" },
        { ...demoVersion(1, "", 9), ...demoSite("npm test") },
      ],
    ],
  ])
  const me = { name: "Dev Demonstração", me: true }
  const upkeep = new Map<string, BlueprintUpkeep>([
    ["bp-demosite", { ...NO_UPKEEP, test: true, responsible: me, editable: true }],
    [
      "snap-demoapi",
      {
        ...NO_UPKEEP,
        test: true,
        refresh: true,
        cron: "0 3 * * 0",
        timeZone: Intl.DateTimeFormat().resolvedOptions().timeZone,
        nextRunAt: nextSunday(t0),
        responsible: me,
        editable: true,
      },
    ],
  ])
  const demoRun = (id: string, version: number, daysAgo: number, end: Partial<BlueprintRun>): BlueprintRun => {
    const at = new Date(t0 - daysAgo * 86_400_000).toISOString()
    return {
      id,
      kind: "test",
      reason: "edit",
      state: "done",
      version,
      createdAt: at,
      startedAt: at,
      finishedAt: at,
      ...end,
    }
  }
  const runs = new Map<string, BlueprintRun[]>([
    [
      "bp-demosite",
      [
        demoRun("run-demo-b", 2, 1, { state: "failed", ...DEMO_FAILURE }),
        demoRun("run-demo-a", 1, 9, { log: "$ npm test\n\n42 testes passaram" }),
      ],
    ],
    ["snap-demoapi", [demoRun("run-demo-c", 1, 9, { kind: "image", reason: "schedule" })]],
  ])
  const replaceRun = (id: string, run: BlueprintRun, status: BlueprintVersion["status"]) => {
    runs.set(
      id,
      runs.get(id)!.map((r) => (r.id === run.id ? run : r))
    )
    versions.set(
      id,
      (versions.get(id) ?? []).map((v) => (v.version === run.version && v.status === "testing" ? { ...v, status } : v))
    )
  }
  /** Termina o teste que já durou o bastante: um comando "false" ou "exit 1" falha. */
  const settleRun = (id: string) => {
    const active = runs.get(id)?.find((r) => !r.finishedAt)
    if (!active || now() - Date.parse(active.createdAt) < DEMO_TEST_MS) return
    const tested = versions.get(id)?.find((v) => v.version === active.version)
    const failed = checksOf(tested?.devcontainer).some((c) => /^false$|exit 1/.test(c))
    replaceRun(
      id,
      {
        ...active,
        state: failed ? "failed" : "done",
        ...(failed ? DEMO_FAILURE : { log: "A preparação terminou." }),
        finishedAt: new Date(now()).toISOString(),
      },
      failed ? "rejected" : "ready"
    )
  }
  const upkeepOf = (id: string): BlueprintUpkeep =>
    upkeep.get(id) ?? { ...NO_UPKEEP, editable: findBlueprint(id).can.includes("blueprint:edit") }
  const openRun = (
    id: string,
    version: number,
    reason: BlueprintRun["reason"],
    kind: BlueprintRun["kind"] = "test"
  ) => {
    counter += 1
    const at = new Date(now()).toISOString()
    const run: BlueprintRun = {
      id: `run-demo${counter}`,
      kind,
      reason,
      state: "testing",
      version,
      createdAt: at,
      startedAt: at,
    }
    runs.set(id, [run, ...(runs.get(id) ?? [])])
    return run
  }
  let exceptions: ImageException[] = []
  let cleanup: ImageCleanup = {
    supported: true,
    mode: "report",
    waitDays: 7,
    lastRunAt: new Date(t0 - 3 * 3_600_000).toISOString(),
    totalBytes: 0,
    leftovers: [3.1e9, 2.4e9, 1.9e9, 1.2e9, 0.8e9, 0.4e9, 0].map((bytes, i) => ({
      ref: `10.43.250.250:5000/remote-agents/${i === 4 ? "agent-acme" : "blueprint-snap-demoapi"}:${7 - i}-3f9c2a7b41de`,
      bytes,
      since: new Date(t0 - (i + 1) * 0.8 * 86_400_000).toISOString(),
    })),
    disk: { available: true, pending: true, pendingBytes: 1.6e9, paused: false },
  }
  const cleanupView = (): ImageCleanup => ({
    ...cleanup,
    totalBytes: cleanup.leftovers.reduce((n, l) => n + l.bytes, 0),
    leftovers: cleanup.leftovers.map((l) =>
      cleanup.mode === "delete"
        ? { ...l, deletesAt: new Date(Date.parse(l.since) + cleanup.waitDays * 86_400_000).toISOString() }
        : l
    ),
  })
  let signingKey = "SHA256:q0fV3nT7bXw1kZr9mYc5uJh2sLd8eAg4iPo6tRxQvNE"
  const findingsOf = (id: string, dockerfile: string) => {
    const team = teams.get(blueprints.find((b) => b.id === id)?.teamId ?? "")?.team.policy
    return demoFindings(id, dockerfile, effectiveRules(organization.policy, team).blueprints, exceptions, now())
  }
  /** As versões com o que as regras de agora dizem de cada uma. */
  const judged = (id: string): BlueprintVersion[] =>
    (versions.get(id) ?? []).map((v) => {
      const imageCheck = demoCheck(findingsOf(id, v.dockerfile), v.dockerfile === "", now())
      if (v.status === "testing" || v.status === "rejected") return { ...v, imageCheck }
      return { ...v, imageCheck, status: imageCheck.blockedReason ? "blocked" : "ready" }
    })
  const findBlueprint = (id: string) => {
    const b = blueprints.find((x) => x.id === id)
    if (!b) {
      throw new ApiError(404, "not_found", "Blueprint não encontrado.")
    }
    return b
  }
  let themes: OrgTheme[] = []
  const proposals: BlueprintProposal[] = [
    {
      id: "prp-demo1",
      sandboxId: "sbx-api",
      name: "API de pagamentos",
      description: "Repositório clonado, dependências instaladas e testes passando.",
      context: "Rode `make test` antes de propor o MR.\nO banco de testes sobe com `make db`.",
      setup: "curl -LsSf https://astral.sh/uv/install.sh | sh\nuv sync",
      createdAt: new Date(t0 - 180_000).toISOString(),
    },
  ]
  const takeProposal = (id: string) => {
    const i = proposals.findIndex((p) => p.id === id)
    if (i < 0) {
      throw new ApiError(404, "not_found", "Proposta não encontrada.")
    }
    return proposals.splice(i, 1)[0]
  }
  const triggers: Trigger[] = []
  let schedules: Schedule[] = []
  let limits = structuredClone(DEMO_LIMITS)
  const policyOf = (s: DemoKeeping) => demoPolicy(limits, organization.policy, teams.get(s.teamId ?? "")?.team.policy)
  const recordings = demoRecordings({
    now,
    policyOf: (id) => {
      const sbx = sandboxes.get(id)
      if (!sbx) throw new ApiError(404, "not_found", "não encontrado")
      return policyOf(sbx).recording
    },
    titleOf: (id) => sandboxes.get(id)?.title ?? id,
  })
  const info = (s: DemoSandbox) => toInfo(s, demoLifecycle(s, policyOf(s), now()))
  /** Recusa ligar mais uma sandbox da pessoa além do limite. */
  const takeSlot = () => {
    const on = [...sandboxes.values()].filter((s) => !s.owner && demoIsOn(s))
    if (limits.runningPerUser && on.length >= limits.runningPerUser) {
      throw new ApiError(
        409,
        "running_limit",
        `O limite é de ${limits.runningPerUser === 1 ? "1 sandbox ligada" : `${limits.runningPerUser} sandboxes ligadas`} ao mesmo tempo.`,
        on.map(({ id, title }) => ({ id, title }))
      )
    }
  }
  type DemoAgent = Omit<Agent, "enabled" | "default">
  const DEFAULT_AGENTS: AgentSettings = { enabled: ["claude", "opencode"], default: "claude" }
  let agentSettings = structuredClone(DEFAULT_AGENTS)
  const builtin = (id: string, name: string, prompt: AgentPrompt, hosts: string[], promptFlag?: string): DemoAgent => ({
    id,
    name,
    args: [id],
    command: id,
    prompt,
    promptFlag,
    hosts,
    env: [],
    custom: false,
    mcpServers: true,
  })
  let agents: DemoAgent[] = [
    builtin("claude", "Claude Code", "argument", [".anthropic.com", ".claude.ai", ".claude.com"]),
    builtin("opencode", "OpenCode", "option", ["opencode.ai", ".opencode.ai"], "--prompt"),
  ]
  const toAgent = (a: AgentInput): DemoAgent => ({
    ...structuredClone(a),
    command: a.args.map((x) => (/^[\w@%+=:,./-]+$/.test(x) ? x : `'${x.replaceAll("'", "'\\''")}'`)).join(" "),
    custom: true,
    mcpServers: !!a.base,
    // A demonstração não constrói imagens: a instalação fica pronta na hora.
    build: a.install?.trim() ? "ready" : undefined,
    updatedBy: "Dev Demonstração",
    updatedAt: new Date().toISOString(),
  })
  const minutesAgo = (minutes: number) => new Date(Date.now() - minutes * 60_000).toISOString()
  const UPLOADS = ["github.com", "githubusercontent.com", "npmjs.org", "pypi.org", "amazonaws.com", "huggingface.co"]
  const acceptsUploads = (host: string) => UPLOADS.some((u) => host.replace(/^\./, "") === u || host.endsWith(`.${u}`))
  const installation = (host: string): NetworkHost => ({
    host,
    allowed: true,
    source: "installation",
    acceptsUploads: acceptsUploads(host),
  })
  let networkHosts: NetworkHost[] = [
    ...[
      ".anthropic.com",
      "github.com",
      ".githubusercontent.com",
      "registry.npmjs.org",
      "pypi.org",
      "deb.debian.org",
    ].map(installation),
    {
      host: ".maven.empresa.com.br",
      allowed: true,
      source: "admin",
      acceptsUploads: false,
      createdBy: "Dev Demonstração",
      createdAt: minutesAgo(60 * 26),
    },
  ]
  let networkGrants: NetworkGrant[] = [
    {
      blueprintId: "linux-claude",
      blueprint: "",
      host: "repo.example.com",
      reason: "Bibliotecas internas do projeto de pagamentos.",
      createdBy: "Dev Demonstração",
      createdAt: minutesAgo(60 * 48),
      expiresAt: new Date(Date.now() + 40 * 86_400_000).toISOString(),
    },
    {
      blueprintId: "",
      blueprint: "",
      teamId: "team-pagamentos",
      host: "registry.example.com",
      reason: "Imagens base do time.",
      createdBy: "Dev Demonstração",
      createdAt: minutesAgo(60 * 72),
      expiresAt: new Date(Date.now() + 21 * 86_400_000).toISOString(),
    },
  ]
  let networkRequests: NetworkRequest[] = [
    {
      id: "nrq-demo1",
      blueprintId: "linux-claude",
      blueprint: "",
      host: "uploads.example.net",
      reason: "Enviar os relatórios de cobertura para o painel do time.",
      requestedBy: "Bia Souza",
      mine: false,
      status: "pending",
      acceptsUploads: true,
      createdAt: minutesAgo(130),
      expiresAt: new Date(Date.now() + 29 * 86_400_000).toISOString(),
    },
    {
      id: "nrq-demo3",
      blueprintId: "",
      blueprint: "",
      teamId: "team-pagamentos",
      host: "git.interno.example.com",
      internal: true,
      reason: "Clonar as bibliotecas do time, que ficam no servidor da empresa.",
      requestedBy: "Bia Campos",
      mine: false,
      status: "pending",
      createdAt: minutesAgo(45),
      expiresAt: new Date(Date.now() + 30 * 86_400_000).toISOString(),
    },
    {
      id: "nrq-demo2",
      blueprintId: "linux-claude",
      blueprint: "",
      host: "paste.example.org",
      reason: "Compartilhar trechos de log.",
      requestedBy: "Dev Demonstração",
      mine: true,
      status: "rejected",
      note: "Use a prévia de portas.",
      decidedBy: "Dev Demonstração",
      decidedAt: minutesAgo(60 * 20),
      createdAt: minutesAgo(60 * 30),
      expiresAt: new Date(Date.now() + 29 * 86_400_000).toISOString(),
    },
  ]
  const named = <T extends { blueprintId: string; teamId?: string }>(item: T): T =>
    item.teamId
      ? { ...item, team: teams.get(item.teamId)?.team.name }
      : { ...item, blueprint: findBlueprint(item.blueprintId).name }
  const answer = (id: string, change: Partial<NetworkRequest>): NetworkRequest => {
    const found = networkRequests.find((r) => r.id === id && r.status === "pending")
    if (!found) throw new ApiError(409, "network_request_answered", "Este pedido já foi respondido ou venceu.")
    Object.assign(found, change, { decidedBy: "Dev Demonstração", decidedAt: new Date().toISOString() })
    return named(found)
  }
  /** O que o agente das sandboxes da demonstração tentou. */
  const refusedHosts = ["download.oracle.com", "uploads.example.net", "registry.yarnpkg.com"]
  /** Liberado, mas o nome aponta para a rede interna. */
  const insideHost = "artefatos.example.com"
  /** O mesmo, e liberar o nome completo resolve. */
  const wildcardHost = "pacotes.interno.example.com"
  const networkLists = new Map<string, { hosts: string[]; revision: number }>()
  const networkOf = (id: string): BlueprintNetwork => {
    const list = networkLists.get(id)
    const organization = networkHosts.filter((h) => h.allowed).map((h) => h.host)
    const granted = networkGrants.filter((g) => g.blueprintId === id)
    const available = [...organization, ...granted.map((g) => g.host)]
    const teamHosts = networkGrants
      .filter((g) => g.teamId && !reaches(available, g.host))
      .map((g) => ({ host: g.host, team: teams.get(g.teamId!)?.team.name ?? "" }))
    const asked = networkRequests.filter((r) => r.blueprintId === id && r.status === "pending").map((r) => r.host)
    return {
      restricted: !!list,
      hosts: (list?.hosts ?? []).map((host) => {
        const grant = reaches(organization, host) ? undefined : granted.find((g) => reaches([g.host], host))
        const inTeams = teamHosts.filter((t) => reaches([t.host], host)).map((t) => t.team)
        return {
          host,
          status: reaches(available, host)
            ? "active"
            : inTeams.length
              ? "team"
              : asked.includes(host)
                ? "pending"
                : "outside",
          teams: inTeams.length ? inTeams : undefined,
          acceptsUploads: acceptsUploads(host),
          granted: !!grant,
          expiresAt: grant?.expiresAt,
        }
      }),
      granted: granted.map(({ host, expiresAt }) => ({ host, expiresAt })),
      revision: list?.revision ?? 0,
      warnings:
        list && !reaches(list.hosts, "github.com")
          ? ["Sandboxes sem conta de código não vão clonar de github.com."]
          : [],
      editable: true,
      available,
      teamHosts,
    }
  }
  /** Outra aba da demonstração pode ter mudado a lista. */
  const sameList = (id: string, revision: number) => {
    if ((networkLists.get(id)?.revision ?? 0) !== revision) {
      throw new ApiError(
        409,
        "network_list_changed",
        "Outra pessoa mudou esta lista. Carregue a atual antes de salvar."
      )
    }
  }
  let networkBlocks: NetworkBlock[] = [
    { host: "download.oracle.com", count: 4, lastAt: minutesAgo(12), blueprints: [] },
    { host: "api.openweathermap.org", count: 1, lastAt: minutesAgo(60 * 5), blueprints: [] },
  ]
  let memoryEnabled = true
  let memories: Memory[] = [
    {
      id: "mem-demo1",
      repo: "gitlab.com/empresa/api",
      title: "Testes de integração",
      summary: "O que subir antes de rodar a suíte completa.",
      content: "Rode `make db` antes de `make test`.\nSem o banco, os testes de repositório são pulados sem aviso.",
      byAgent: true,
      ownerId: "demo",
      ownerName: "Dev Demonstração",
      can: MEMORY_CAN,
      createdAt: new Date(t0 - 86_400_000).toISOString(),
      updatedAt: new Date(t0 - 7_200_000).toISOString(),
    },
  ]
  const findMemory = (id: string) => {
    const note = memories.find((m) => m.id === id)
    if (!note) {
      throw new ApiError(404, "not_found", "Nota não encontrada.")
    }
    return note
  }
  const access: Access = {
    local: true,
    localRequired: false,
    sso: true,
    callbackUrl: "https://agentes.exemplo.com/api/auth/callback",
    providers: [],
    people: [
      {
        id: "demo",
        name: "Dev Demonstração",
        email: "demo@localhost",
        role: "admin",
        origin: "sso",
        roleFixed: true,
        disabled: false,
        secondFactor: false,
        createdAt: new Date(t0 - 864_000_000).toISOString(),
      },
      {
        id: "bia",
        name: "Bia Campos",
        email: "bia@example.com",
        role: "dev",
        origin: "sso",
        roleFixed: false,
        disabled: false,
        secondFactor: false,
        managed: true,
        createdAt: new Date(t0 - 432_000_000).toISOString(),
      },
      {
        id: "caio",
        name: "Caio Prado",
        email: "caio@example.com",
        role: "dev",
        origin: "sso",
        roleFixed: false,
        disabled: true,
        secondFactor: false,
        blockedByProvider: true,
        managed: true,
        createdAt: new Date(t0 - 432_000_000).toISOString(),
      },
      {
        id: "caio",
        name: "Caio Prado",
        email: "caio@example.com",
        role: "dev",
        origin: "local",
        roleFixed: false,
        disabled: false,
        secondFactor: true,
        createdAt: new Date(t0 - 216_000_000).toISOString(),
      },
    ],
  }
  let secondFactor: { since: string; recoveryLeft: number } | undefined
  const demoCodes = () => {
    if (secondFactor) secondFactor.recoveryLeft = 10
    return { recoveryCodes: Array.from({ length: 10 }, (_, i) => demoRecoveryCode(i)) }
  }
  /** Como os do servidor: base32 minúsculo, em quatro grupos. */
  const demoRecoveryCode = (n: number) => {
    const letters = "abcdefghijklmnopqrstuvwxyz234567"
    const code = Array.from({ length: 16 }, (_, i) => letters[(n * 13 + i * (2 * n + 7) + 5) % 32]).join("")
    return code.match(/.{4}/g)!.join("-")
  }
  const demoFactor = () => ({
    secret: "JBSWY3DPEHPK3PXPJBSWY3DPEHPK3PXP",
    uri: "otpauth://totp/Remote%20Agents:demo%40localhost?secret=JBSWY3DPEHPK3PXPJBSWY3DPEHPK3PXP&issuer=Remote%20Agents",
  })
  const newDirectory = (provider: string): Directory => ({
    provider,
    url: "https://agentes.exemplo.com/api/scim/v2",
    enabled: false,
    claim: "sub",
    maxBlocksPerHour: 10,
    maxLeavesPerHour: 10,
    tokens: [],
    total: 0,
    off: 0,
    attention: [],
    pending: {},
  })
  const directories = new Map<string, Directory>([
    [
      SSO_PROVIDER,
      {
        ...newDirectory(SSO_PROVIDER),
        enabled: true,
        total: 24,
        off: 2,
        lastChangeAt: new Date(t0 - 7_200_000).toISOString(),
        problem:
          "o freio segurou o desligamento de davi@example.com: já foram muitos na última hora. Se estiver certo, aumente o limite",
        problemAt: new Date(t0 - 7_200_000).toISOString(),
        tokens: [
          {
            id: "sct-demo",
            hint: "9f3a",
            createdAt: new Date(t0 - 432_000_000).toISOString(),
            lastUsedAt: new Date(t0 - 7_200_000).toISOString(),
          },
        ],
        attention: [
          { problem: "lost", name: "Bia Campos", email: "bia@example.com", userId: "bia" },
          { problem: "waiting", name: "Elisa Nunes", email: "elisa@example.com" },
          { problem: "other_account", name: "Caio Prado", email: "caio@example.com", userId: "caio-senha" },
        ],
        pending: { lost: 1, waiting: 1, other_account: 1 },
      },
    ],
  ])
  const directoryOf = (provider: string) => directories.get(provider) ?? newDirectory(provider)
  const loginGroups = new Map<string, LoginGroups>([
    [
      SSO_PROVIDER,
      {
        provider: SSO_PROVIDER,
        source: "scim",
        scim: true,
        claim: "groups",
        adminGroup: "",
        revision: "1",
        links: [
          { group: "Pagamentos: cuidam", groupId: "scg-cuidam", teamId: "team-pagamentos", role: "maintainer" },
          { group: "Pagamentos", groupId: "scg-pagamentos", teamId: "team-pagamentos", role: "member" },
        ],
        received: [
          { id: "scg-cuidam", name: "Pagamentos: cuidam", members: 1, pending: {}, issues: [] },
          {
            id: "scg-pagamentos",
            name: "Pagamentos e assinaturas",
            members: 9,
            pending: { unknown: 1, waiting: 1 },
            issues: [
              { state: "unknown", name: "7c1e4d0a-58b2-4f6e-9a37-0d2b6c8e1f45" },
              { state: "waiting", name: "Elisa Nunes" },
            ],
          },
          { id: "scg-todos", name: "Todos", members: 24, pending: {}, issues: [] },
        ],
      },
    ],
  ])
  const groupsOf = (provider: string): LoginGroups =>
    loginGroups.get(provider) ?? {
      provider,
      source: "login",
      claim: "",
      adminGroup: "",
      links: [],
      revision: "0",
      scim: directoryOf(provider).enabled,
      received: [],
    }
  const place = (id: string, device: string, age: number, unused: number): LoginPlace => ({
    id,
    device,
    createdAt: new Date(t0 - age).toISOString(),
    lastSeenAt: new Date(t0 - unused).toISOString(),
    endsAt: new Date(t0 - age + 12 * 3_600_000).toISOString(),
    current: id === "lgn-1",
  })
  const agentLogins: AgentLogin[] = [
    {
      agent: "claude",
      name: "Claude Code",
      state: "known",
      account: "3f0c2a51-7f1d-4c58-9d0e-5a7be1c60a42/91b6d8e0-2c44-4e0f-8a3b-0d5f7c2e9a18",
      seenAt: new Date(now() - 1_800_000).toISOString(),
      hint: "Onde a sua conta estiver aberta no Claude Code, claude auth status mostra o orgId dela, que é a primeira parte do id.",
    },
    { agent: "opencode", name: "OpenCode", state: "apart", account: "" },
  ]
  const guardedLogin = (agent: string, account: string) => {
    const login = agentLogins.find((l) => l.agent === agent && l.state !== "apart")
    if (!login) throw new ApiError(404, "not_found", "não encontrado")
    if (login.state === "none" || login.account !== account) {
      throw new ApiError(409, "conflict", "o login mudou de novo; confira a conta que aparece agora")
    }
    return login
  }
  let loginPlaces = [
    place("lgn-1", "Chrome no macOS", 7_200_000, 0),
    place("lgn-2", "Safari no iPad", 18_000_000, 10_800_000),
    place("lgn-3", "", 36_000_000, 30_000_000),
  ]
  const demoLoginTime = (): LoginTime => {
    const { maxSeconds, idleSeconds } = effectiveRules(organization.policy).login
    return {
      endsIn: maxSeconds.value,
      idleSeconds: idleSeconds.value,
      ...(idleSeconds.value > 0 && { idleIn: idleSeconds.value }),
    }
  }
  let tokenPolicy: ApiTokenPolicy = { enabled: true, maxDays: 90, loginDays: 30 }
  const demoToken = (t: Pick<ApiToken, "id" | "name" | "scopes" | "hint"> & Partial<ApiToken>): ApiToken => ({
    ownerId: "demo",
    owner: "Dev Demonstração",
    ownerEmail: "demo@localhost",
    createdAt: new Date(t0 - 25 * 86_400_000).toISOString(),
    expiresAt: new Date(t0 + 60 * 86_400_000).toISOString(),
    expired: false,
    needsLogin: false,
    ...t,
  })
  let apiTokens: ApiToken[] = [
    demoToken({
      id: "tok-ci",
      name: "CI do projeto api",
      scopes: ["sandboxes:write", "tasks:read"],
      hint: "9f3a",
      lastUsedAt: new Date(t0 - 3_600_000).toISOString(),
    }),
    demoToken({
      id: "tok-painel",
      name: "Painel da equipe",
      scopes: ["sandboxes:read", "tasks:read", "schedules:read"],
      hint: "c07e",
      expiresAt: new Date(t0 + 5.5 * 86_400_000).toISOString(),
      lastUsedAt: new Date(t0 - 86_400_000).toISOString(),
    }),
    demoToken({
      id: "tok-antigo",
      name: "Teste local",
      scopes: ["memories:write"],
      hint: "41bd",
      createdAt: new Date(t0 - 40 * 86_400_000).toISOString(),
      expiresAt: new Date(t0 - 10 * 86_400_000).toISOString(),
      expired: true,
    }),
    demoToken({
      id: "tok-bia",
      ownerId: "bia",
      owner: "Bia Campos",
      ownerEmail: "bia@example.com",
      name: "Relatório semanal",
      scopes: ["schedules:write"],
      hint: "e2d8",
      needsLogin: true,
    }),
  ]
  let webhookPolicy: WebhookPolicy = { enabled: true, hosts: [] }
  const demoWebhook = (w: Pick<Webhook, "id" | "name" | "host" | "events"> & Partial<Webhook>): Webhook => ({
    scope: "personal",
    ownerId: "demo",
    owner: "Dev Demonstração",
    url: `https://${w.host}/webhook`,
    state: "active",
    createdAt: new Date(t0 - 12 * 86_400_000).toISOString(),
    can: WEBHOOK_CAN,
    ...w,
  })
  let webhooks: Webhook[] = [
    demoWebhook({
      id: "whk-chat",
      name: "Aviso no chat da equipe",
      host: "chat.example.com",
      events: ["task.waiting", "task.failed", "session.waiting"],
      lastDeliveredAt: new Date(t0 - 240_000).toISOString(),
    }),
    demoWebhook({
      id: "whk-ci",
      name: "Pipeline de homologação",
      scope: "team",
      teamId: "team-pagamentos",
      host: "ci.example.com",
      events: ["change.opened"],
      failingSince: new Date(t0 - 5 * 3_600_000).toISOString(),
      lastDeliveredAt: new Date(t0 - 30 * 3_600_000).toISOString(),
    }),
    demoWebhook({
      id: "whk-painel",
      name: "Painel antigo",
      scope: "organization",
      host: "painel.example.com",
      events: ["task.started", "task.completed", "task.failed"],
      state: "failed",
      failingSince: new Date(t0 - 4 * 86_400_000).toISOString(),
    }),
    demoWebhook({
      id: "whk-siem",
      name: "Cópia da auditoria",
      scope: "organization",
      host: "siem.example.com",
      events: ["audit.recorded"],
      lastDeliveredAt: new Date(t0 - 60_000).toISOString(),
      auditGap: {
        since: new Date(t0 - 3 * 86_400_000).toISOString(),
        until: new Date(t0 - 3 * 86_400_000 + 5_400_000).toISOString(),
      },
    }),
    demoWebhook({
      id: "whk-bia",
      ownerId: "bia",
      owner: "Bia Campos",
      name: "Relatório da Bia",
      host: "relatorio.example.org",
      url: undefined,
      events: ["sandbox.created", "sandbox.deleted"],
      can: verbs("webhook", "delete view"),
    }),
  ]
  const demoDelivery = (
    d: Pick<WebhookDelivery, "id" | "type" | "status"> & Partial<WebhookDelivery>,
    ago: number
  ): WebhookDelivery => {
    const createdAt = new Date(t0 - ago).toISOString()
    const data = {
      sandbox: { id: "sbx-api", state: "running", repository: "https://gitlab.com/empresa/api" },
      owner: { id: "demo", name: "Dev Demonstração" },
    }
    return {
      eventId: `evt-${d.id}`,
      manual: d.type === "ping",
      attempts: 1,
      lastAttemptAt: createdAt,
      createdAt,
      body: JSON.stringify({ id: `evt-${d.id}`, type: d.type, version: 1, timestamp: createdAt, data }),
      ...d,
    }
  }
  const deliveries: Record<string, WebhookDelivery[]> = {
    "whk-chat": [
      demoDelivery(
        { id: "whd-4", type: "session.waiting", status: "delivered", statusCode: 204, durationMs: 182 },
        240_000
      ),
      demoDelivery(
        { id: "whd-3", type: "task.failed", status: "delivered", statusCode: 200, durationMs: 940, attempts: 3 },
        5_400_000
      ),
      demoDelivery(
        { id: "whd-2", type: "task.waiting", status: "discarded", attempts: 0, body: undefined },
        90_000_000
      ),
      demoDelivery({ id: "whd-1", type: "ping", status: "delivered", statusCode: 204, durationMs: 121 }, 172_800_000),
    ],
    "whk-ci": [
      demoDelivery(
        {
          id: "whd-6",
          type: "change.opened",
          status: "pending",
          attempts: 6,
          error: "tls",
          nextAttemptAt: new Date(t0 + 2_400_000).toISOString(),
        },
        18_000_000
      ),
      demoDelivery(
        { id: "whd-5", type: "ping", status: "failed", error: "rejected", statusCode: 502, durationMs: 311 },
        21_600_000
      ),
    ],
    "whk-painel": [
      demoDelivery(
        { id: "whd-7", type: "task.completed", status: "failed", error: "no_answer", attempts: 14 },
        345_600_000
      ),
    ],
  }
  const demoSecret = () => {
    counter += 1
    return `whsec_${btoa(`demonstracao-${String(counter).padStart(17, "0")}`)}`
  }
  const findWebhook = (id: string) => {
    const hook = webhooks.find((w) => w.id === id)
    if (!hook) throw new ApiError(404, "not_found", "Webhook não encontrado.")
    return hook
  }
  /** Na demonstração tudo o que se envia chega. */
  const demoSend = (id: string, type: string, sent: Partial<WebhookDelivery> = {}) => {
    counter += 1
    const delivery = { id: `whd-demo${counter}`, type, status: "delivered" as const, statusCode: 204, durationMs: 140 }
    deliveries[id] = [demoDelivery({ ...delivery, ...sent, manual: true }, t0 - now()), ...(deliveries[id] ?? [])]
    findWebhook(id).lastDeliveredAt = new Date(now()).toISOString()
  }
  const findPerson = (id: string) => {
    const person = access.people.find((p) => p.id === id)
    if (!person) {
      throw new ApiError(404, "not_found", "Pessoa não encontrada.")
    }
    return person
  }
  const findTrigger = (id: string) => {
    const trigger = triggers.find((t) => t.id === id)
    if (!trigger) throw new ApiError(404, "not_found", "Gatilho não encontrado.")
    return trigger
  }
  const tasks: Task[] = [
    {
      id: "tsk-demo1",
      sandboxId: "sbx-api",
      session: "fix-auth",
      project: "empresa/api",
      issueIid: 128,
      issueUrl: "https://gitlab.com/empresa/api/-/issues/128",
      title: "Login falha com senha expirada",
      branch: "agent/issue-128",
      state: "running",
      board: {
        stage: "waiting",
        column: "Aguardando",
        board: "Sprint",
        url: "https://gitlab.com/empresa/api/-/boards/7",
      },
      fix: {
        number: 57,
        url: "https://gitlab.com/empresa/api/-/merge_requests/57",
        state: "stopped",
        attempts: 1,
        limit: 2,
        detail: "a mesma falha voltou depois da correção",
        jobs: [{ id: "9101", name: "test", url: "https://gitlab.com/empresa/api/-/jobs/9101" }],
        updatedAt: new Date(t0 - 60_000).toISOString(),
      },
      createdAt: new Date(t0 - 2_400_000).toISOString(),
      updatedAt: new Date(t0 - 60_000).toISOString(),
      can: ["task:follow", "task:view"],
    },
  ]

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
    return info(sbx)
  }

  const budgets = demoBudgets(now)
  /** O mês em que o time atingiu a verba, se ela impede. */
  const blockedBudget = async (teamId?: string): Promise<Policy["budget"]> => {
    const { month, amount, spent = 0, block } = teamId ? await budgets.getTeamBudget(teamId) : {}
    return block && month && amount && spent >= amount ? { month, returnsOn: nextMonth(month) } : undefined
  }

  const { countPlaybook, ...profiles } = demoProfiles(now)
  /** O pedido que a primeira sessão de cada sandbox ainda não usou. */
  const prompts = new Map<string, SandboxPrompt>()
  /** O playbook escolhido, com o conteúdo da versão, e as instruções que saem dele. */
  const pinPlaybook = async (choice: PlaybookChoice): Promise<{ playbook: TriggerPlaybook; instructions: string }> => {
    const { playbook: content } = await profiles.getProfileItem(choice.id, choice.version)
    if (!content) throw new ApiError(404, "not_found", "Esse playbook não existe.")
    return { playbook: { ...choice, content }, instructions: fillPlaybook(content, choice.values, choice.event) }
  }
  const policyFile = demoPolicyFile(
    async () => ({ ...organization.policy, apiTokens: tokenPolicy, profiles: await profiles.getProfilePolicy() }),
    async ({ apiTokens: tokens, profiles: skills, ...policy }) => {
      organization = { ...organization, policy: policy as unknown as Organization["policy"] }
      tokenPolicy = tokens as ApiTokenPolicy
      await profiles.setProfilePolicy(skills as ProfilePolicy)
    }
  )

  const sandboxRules = (id: string) =>
    effectiveRules(organization.policy, teams.get(find(id).teamId ?? "")?.team.policy).sandbox
  const webEditors = demoWebEditor({ now, rules: sandboxRules })
  const api: PlatformApi = {
    ...profiles,
    ...demoVariables({
      now,
      enabled: (teamId) => effectiveRules(organization.policy, findTeam(teamId).team.policy).sandbox.teamVariables,
      tasks: (teamId) =>
        effectiveRules(organization.policy, teams.get(teamId ?? "")?.team.policy).sandbox.taskVariables.value,
      sandbox: (id) => find(id),
    }),
    ...demoEditor({ now, rules: sandboxRules }),
    ...webEditors.api,
    ...budgets,
    ...demoRetention(),
    ...recordings.api,
    ...policyFile,
    async me() {
      return {
        id: "demo",
        email: "demo@localhost",
        name: "Dev Demonstração",
        role: "admin",
        local: true,
        can: [
          "access:manage",
          "agents:manage",
          "agents:use",
          "audit:export",
          "audit:read",
          "budgets:manage",
          "chat:manage",
          "images:exceptions",
          "images:clean",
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
        ],
        teams: myTeams(),
      }
    },
    async logout() {
      return { logoutUrl: "" }
    },
    async getLoginOptions() {
      return { local: access.local, sso: access.sso, providers: access.providers.filter((p) => p.enabled) }
    },
    async loginWithPassword() {},
    async startLoginFactor() {
      return demoFactor()
    },
    async finishLogin() {
      return { recoveryCodes: [] }
    },
    async getSecondFactor() {
      const rule = effectiveRules(organization.policy).login.secondFactor.value
      return { enabled: !!secondFactor, recoveryLeft: 0, ...secondFactor, required: rule !== "optional" }
    },
    async startSecondFactor() {
      return demoFactor()
    },
    async confirmSecondFactor(code, revokeTokens) {
      if (!/^\d{6}$/.test(code)) throw new ApiError(422, "wrong_code", "código errado ou vencido")
      if (revokeTokens) dropAccess()
      secondFactor = { since: new Date(now()).toISOString(), recoveryLeft: 0 }
      return demoCodes()
    },
    async renewRecoveryCodes() {
      return demoCodes()
    },
    async disableSecondFactor() {
      secondFactor = undefined
    },
    async getLoginTime() {
      return demoLoginTime()
    },
    async touchLogin() {
      ownerSeen = now()
      return demoLoginTime()
    },
    async getAgentLogins() {
      return structuredClone({ confirm: effectiveRules(organization.policy).sandbox.confirmLogin, items: agentLogins })
    },
    async confirmAgentLogin(agent, account) {
      Object.assign(guardedLogin(agent, account), { state: account ? "known" : "unknown", previous: undefined })
    },
    async eraseAgentLogin(agent, account) {
      Object.assign(guardedLogin(agent, account), { state: "none", account: "", previous: undefined })
    },
    async listLoginPlaces() {
      return structuredClone(loginPlaces)
    },
    async endLoginPlace(id) {
      loginPlaces = loginPlaces.filter((p) => p.id !== id)
    },
    async endLoginPlaces(others) {
      loginPlaces = loginPlaces.filter((p) => others && p.current)
      return { logoutUrl: "" }
    },
    async changePassword(_current, _next, revokeTokens) {
      if (revokeTokens) dropAccess()
    },
    async getLimits() {
      const usage = demoUsage([...sandboxes.values()], policyOf, now())
      return { limits: structuredClone(limits), defaults: structuredClone(DEMO_DEFAULT_LIMITS), usage }
    },
    async previewLimits(next) {
      if (next.sizes.some((s) => !s.name.trim())) {
        throw new ApiError(422, "validation_failed", "dê a cada tamanho um nome de até 40 caracteres")
      }
      return demoEffect([...sandboxes.values()], limits, next, now())
    },
    async getPolicy(teamId) {
      const team = teamId ? findTeam(teamId).team.policy : undefined
      return { ...demoPolicy(limits, organization.policy, team), budget: await blockedBudget(teamId) }
    },
    async countWebEditors() {
      return { editors: webEditors.open() }
    },
    async countDockerSandboxes() {
      return 0 // nenhum blueprint da demonstração tem Docker
    },
    async setLimits(next) {
      limits = structuredClone(next)
    },
    async resetLimits() {
      limits = structuredClone(DEMO_DEFAULT_LIMITS)
    },
    async listAgents() {
      return agents.map((a) => ({
        ...a,
        hosts: [...a.hosts],
        enabled: agentSettings.enabled.includes(a.id),
        default: agentSettings.default === a.id,
      }))
    },
    async setAgents(next) {
      if (!next.enabled.includes(next.default)) {
        throw new ApiError(422, "invalid_input", "O agente padrão precisa estar homologado.")
      }
      agentSettings = structuredClone(next)
    },
    async resetAgents() {
      agentSettings = structuredClone(DEFAULT_AGENTS)
    },
    async createAgent(input) {
      if (agents.some((a) => a.id === input.id)) {
        throw new ApiError(409, "conflict", `Já existe um agente "${input.id}".`)
      }
      const agent = toAgent(input)
      agents = [...agents, agent]
      return { ...structuredClone(agent), enabled: false, default: false }
    },
    async updateAgent(id, input) {
      const agent = { ...toAgent(input), id }
      agents = agents.map((a) => (a.id === id ? agent : a))
      return {
        ...structuredClone(agent),
        enabled: agentSettings.enabled.includes(id),
        default: agentSettings.default === id,
      }
    },
    async deleteAgent(id) {
      if (agentSettings.default === id) {
        throw new ApiError(409, "conflict", "Torne outro agente o padrão antes de apagar este.")
      }
      agents = agents.filter((a) => a.id !== id)
      agentSettings.enabled = agentSettings.enabled.filter((e) => e !== id)
    },
    async listNetworkHosts() {
      return structuredClone(networkHosts).sort((a, b) =>
        a.host.replace(/^\./, "").localeCompare(b.host.replace(/^\./, ""))
      )
    },
    async allowNetworkHost(raw) {
      const host = demoHost(raw)
      const existing = networkHosts.find((h) => h.host === host)
      if (existing) {
        existing.allowed = true
        return { ...existing }
      }
      const added: NetworkHost = {
        host,
        allowed: true,
        source: "admin",
        acceptsUploads: acceptsUploads(host),
        createdBy: "Dev Demonstração",
        createdAt: new Date().toISOString(),
      }
      networkHosts.push(added)
      networkBlocks = networkBlocks.filter((b) => b.host !== host && !(host.startsWith(".") && b.host.endsWith(host)))
      return { ...added }
    },
    async removeNetworkHost(host) {
      const found = networkHosts.find((h) => h.host === host)
      if (!found) throw new ApiError(404, "not_found", "Destino não encontrado.")
      if (found.source === "installation") found.allowed = false
      else networkHosts = networkHosts.filter((h) => h !== found)
    },
    async listNetworkBlocks() {
      return networkBlocks.map((b) => ({ ...b, blueprints: [findBlueprint("linux-claude").name] }))
    },
    async getNetworkIdentity() {
      return { state: "ok" }
    },
    async listNetworkRequests() {
      return networkRequests.map(named)
    },
    async requestNetworkHost({ blueprintId = "", teamId, sandboxId, host: raw, reason }) {
      const host = demoHost(raw)
      const again = networkRequests.find(
        (r) => r.blueprintId === blueprintId && r.teamId === teamId && r.host === host && r.status === "pending"
      )
      if (again) return named(again)
      const added: NetworkRequest = {
        id: `nrq-${Date.now()}`,
        blueprintId,
        blueprint: "",
        teamId,
        host,
        internal: !!sandboxId && host === wildcardHost,
        reason,
        requestedBy: "Dev Demonstração",
        mine: true,
        status: "pending",
        acceptsUploads: acceptsUploads(host),
        createdAt: new Date().toISOString(),
        expiresAt: new Date(Date.now() + 30 * 86_400_000).toISOString(),
      }
      networkRequests = [added, ...networkRequests]
      return named(added)
    },
    async withdrawNetworkRequest(id) {
      networkRequests = networkRequests.filter((r) => r.id !== id)
    },
    async approveNetworkRequest(id, { days = 90, forever, note }) {
      const request = answer(id, { status: "approved", note })
      networkGrants.push({
        blueprintId: request.blueprintId,
        blueprint: "",
        teamId: request.teamId,
        host: request.host,
        reason: request.reason ?? "",
        createdBy: "Dev Demonstração",
        createdAt: new Date().toISOString(),
        expiresAt: forever ? undefined : new Date(Date.now() + days * 86_400_000).toISOString(),
      })
      return request
    },
    async rejectNetworkRequest(id, note) {
      return answer(id, { status: "rejected", note })
    },
    async listNetworkGrants() {
      return networkGrants.map(named)
    },
    async revokeNetworkGrant(blueprintId, host) {
      networkGrants = networkGrants.filter((g) => g.blueprintId !== blueprintId || g.host !== host)
    },
    async getTeamNetwork(id) {
      findTeam(id)
      return {
        hosts: networkGrants
          .filter((g) => g.teamId === id)
          .map(({ host, expiresAt }) => ({ host, expiresAt, acceptsUploads: acceptsUploads(host) })),
        waiting: networkRequests.filter((r) => r.teamId === id && r.status === "pending").map((r) => r.host),
      }
    },
    async revokeTeamHost(teamId, host) {
      networkGrants = networkGrants.filter((g) => g.teamId !== teamId || g.host !== host)
    },
    async getSandboxNetwork(id) {
      const { blueprint: blueprintId, teamId } = find(id)
      const view = networkOf(blueprintId)
      const listed = view.hosts.map((h) => h.host)
      const mine = (r: { blueprintId: string; teamId?: string }) =>
        r.teamId ? r.teamId === teamId : r.blueprintId === blueprintId
      const pending = networkRequests.filter((r) => mine(r) && r.status === "pending")
      const granted = networkGrants.filter(mine).map((g) => g.host)
      const fullName: SandboxBlock = {
        host: wildcardHost,
        cause: "wildcard",
        next: pending.some((r) => r.host === wildcardHost) ? "pending" : "request",
        count: 2,
        lastAt: minutesAgo(5),
      }
      return {
        blueprintId,
        blueprint: findBlueprint(blueprintId).name,
        teamId,
        team: teamId && findTeam(teamId).team.name,
        for: teamId ? ["team", "blueprint"] : ["blueprint"],
        blocks: refusedHosts
          .filter((h) => !granted.includes(h))
          .filter((h) => !reaches(view.available ?? [], h) || (view.restricted && !reaches(listed, h)))
          .map((host, i) => {
            const open = reaches(view.available ?? [], host)
            const next = open ? "include" : pending.some((r) => r.host === host) ? "pending" : "request"
            return {
              host,
              cause: open ? "blueprint" : "organization",
              next,
              count: i * 2 + 1,
              lastAt: minutesAgo(9 + i * 40),
            } as SandboxBlock
          })
          .concat({ host: insideHost, cause: "address", next: "none", count: 1, lastAt: minutesAgo(3) })
          .concat(granted.includes(wildcardHost) ? [] : fullName),
      }
    },
    async getAccess() {
      return structuredClone(access)
    },
    async setLocalLogin(enabled) {
      access.local = enabled
    },
    async saveLoginProvider(id, req) {
      counter += 1
      const saved = { ...req, id: id ?? `idp-demo${counter}`, clientSecret: undefined }
      access.providers = id ? access.providers.map((p) => (p.id === id ? saved : p)) : [...access.providers, saved]
      return saved
    },
    async deleteLoginProvider(id) {
      access.providers = access.providers.filter((p) => p.id !== id)
      loginGroups.delete(id)
      directories.delete(id)
    },
    async getLoginGroups(provider) {
      return structuredClone(groupsOf(provider))
    },
    async setLoginGroups(provider, groups) {
      const old = groupsOf(provider)
      const saved = { ...old, ...structuredClone(groups), revision: String(Number(old.revision) + 1) }
      loginGroups.set(provider, saved)
      for (const { team, members } of teams.values()) {
        const linked =
          provider === SSO_PROVIDER &&
          (saved.source === "scim" || saved.claim !== "") &&
          saved.links.some((l) => l.teamId === team.id)
        for (const m of members) if (m.fromGroup) m.fixed = linked
      }
      return structuredClone(saved)
    },
    async getDirectory(provider) {
      return structuredClone(directoryOf(provider))
    },
    async setDirectory(provider, req) {
      const saved = { ...directoryOf(provider), ...req, problem: undefined, problemAt: undefined }
      directories.set(provider, saved)
      return structuredClone(saved)
    },
    async createDirectoryToken(provider, expiresInDays) {
      const directory = directoryOf(provider)
      if (directory.tokens.length >= 2) {
        throw new ApiError(409, "conflict", "Já há 2 tokens valendo; revogue o que o provedor não usa mais.")
      }
      counter += 1
      const secret = `rsc_${String(counter).padStart(64, "0")}`
      const until = new Date(now() + 604_800_000).toISOString()
      const token = {
        id: `sct-demo${counter}`,
        hint: secret.slice(-4),
        createdAt: new Date(now()).toISOString(),
        ...(expiresInDays > 0 && { expiresAt: new Date(now() + expiresInDays * 86_400_000).toISOString() }),
      }
      const tokens = [token, ...directory.tokens.map((t) => ({ ...t, expiresAt: until }))]
      directories.set(provider, { ...directory, tokens })
      return { ...token, secret }
    },
    async revokeDirectoryToken(provider, id) {
      const directory = directoryOf(provider)
      directories.set(provider, { ...directory, tokens: directory.tokens.filter((t) => t.id !== id) })
    },
    async createPerson(req) {
      counter += 1
      const createdAt = new Date(now()).toISOString()
      const person = {
        ...req,
        id: `usr-demo${counter}`,
        origin: "local",
        roleFixed: false,
        disabled: false,
        secondFactor: false,
        createdAt,
      }
      access.people.push(person)
      return { person, password: "senha-de-demonstracao" }
    },
    async listApiTokens() {
      return structuredClone(apiTokens.filter((t) => t.ownerId === "demo"))
    },
    async listAllApiTokens() {
      return structuredClone(apiTokens)
    },
    async createApiToken({ name, scopes, expiresInDays }) {
      if (apiTokens.some((t) => t.ownerId === "demo" && t.name === name)) {
        throw new ApiError(409, "conflict", `Você já tem um token chamado "${name}".`)
      }
      counter += 1
      const secret = `rat_${String(counter).padStart(64, "0")}`
      const token = demoToken({
        id: `tok-demo${counter}`,
        name,
        scopes,
        hint: secret.slice(-4),
        createdAt: new Date(now()).toISOString(),
        expiresAt: new Date(now() + expiresInDays * 86_400_000).toISOString(),
      })
      apiTokens = [token, ...apiTokens]
      return { ...token, secret }
    },
    async revokeApiToken(id) {
      apiTokens = apiTokens.filter((t) => t.id !== id)
    },
    async getApiTokenPolicy() {
      return { ...tokenPolicy }
    },
    async setApiTokenPolicy(policy) {
      tokenPolicy = { ...policy }
    },
    async listWebhooks() {
      return structuredClone(webhooks).map((w) => ({ ...w, ...(!webhookPolicy.enabled && { blocked: "policy" }) }))
    },
    async createWebhook(req) {
      counter += 1
      const host = new URL(req.url).hostname
      const hook = demoWebhook({ ...req, id: `whk-demo${counter}`, host, createdAt: new Date(now()).toISOString() })
      webhooks = [hook, ...webhooks]
      return { ...hook, secret: demoSecret() }
    },
    async updateWebhook(id, patch) {
      const old = findWebhook(id)
      const copies = (w: Webhook) => w.state === "active" && w.events.includes("audit.recorded")
      const did = copies(old)
      const hook = Object.assign(old, patch)
      const at = new Date(now()).toISOString()
      if (did && !copies(hook)) hook.auditGap = { since: at }
      if (!did && copies(hook) && hook.auditGap) hook.auditGap.until ??= at
      hook.host = new URL(hook.url!).hostname
      if (patch.state === "active") delete hook.failingSince
      return structuredClone(hook)
    },
    async deleteWebhook(id) {
      webhooks = webhooks.filter((w) => w.id !== id)
    },
    async rotateWebhookSecret(id) {
      findWebhook(id)
      return { secret: demoSecret() }
    },
    async pingWebhook(id) {
      demoSend(id, "ping")
    },
    async listWebhookDeliveries(id) {
      return { items: structuredClone(deliveries[id] ?? []), nextCursor: null }
    },
    async resendWebhookDelivery(id, deliveryId) {
      const sent = deliveries[id]?.find((d) => d.id === deliveryId)
      if (!sent) throw new ApiError(404, "not_found", "Entrega não encontrada.")
      demoSend(id, sent.type, { eventId: sent.eventId, body: sent.body })
    },
    async getWebhookPolicy() {
      return structuredClone(webhookPolicy)
    },
    async setWebhookPolicy(policy) {
      webhookPolicy = structuredClone(policy)
    },
    async setPersonAccess(id, change) {
      Object.assign(findPerson(id), change)
    },
    async resetPersonSecondFactor(id) {
      findPerson(id).secondFactor = false
    },
    async endPersonLogins(id) {
      if (!access.people.some((p) => p.id === id)) throw new ApiError(404, "not_found", "não encontrado")
      return { ended: id === "bia" ? 2 : 0 }
    },
    async resetPersonPassword(id) {
      findPerson(id)
      return { password: "senha-de-demonstracao" }
    },
    async getOrganization() {
      return structuredClone(organization)
    },
    async setOrganization(next) {
      organization = structuredClone(next)
      return structuredClone(organization)
    },
    async getOrganizationRepos() {
      return structuredClone(organizationRepos)
    },
    async setOrganizationRepos(change) {
      organizationRepos = changeRule(organizationRepos, change)
      return structuredClone(organizationRepos)
    },
    async getOrganizationReposImpact(rule) {
      return impactOf(organizationRepos, rule, () => true)
    },
    async getTeamRepos(id) {
      findTeam(id)
      return structuredClone(teamRule(id))
    },
    async setTeamRepos(id, change) {
      findTeam(id)
      teamRepos.set(id, changeRule(teamRule(id), change))
      return structuredClone(teamRule(id))
    },
    async getTeamReposImpact(id, rule) {
      findTeam(id)
      return impactOf(teamRule(id), rule, (r) => r.teamId === id)
    },
    async listTeams() {
      return [...teams.values()].map(toTeam).sort((a, b) => a.name.localeCompare(b.name))
    },
    async createTeam(name) {
      if ([...teams.values()].some(({ team }) => team.name.toLowerCase() === name.toLowerCase())) {
        throw new ApiError(409, "conflict", "Já existe um time com esse nome.")
      }
      counter += 1
      const id = `team-demo${counter}`
      teams.set(id, { team: { id, name, policy: { maintainersEdit: true } }, members: [] })
      return toTeam(findTeam(id))
    },
    async updateTeam(id, { name, policy }) {
      Object.assign(findTeam(id).team, { name, policy })
      return toTeam(findTeam(id))
    },
    async deleteTeam(id) {
      findTeam(id)
      teams.delete(id)
      connections = connections.filter((c) => c.teamId !== id)
      for (const g of loginGroups.values()) g.links = g.links.filter((l) => l.teamId !== id)
      for (const s of sandboxes.values()) {
        if (s.teamId === id) s.teamId = undefined
      }
    },
    async listTeamMembers(teamId) {
      return structuredClone(findTeam(teamId).members)
    },
    async addTeamMember(teamId, email, role) {
      const { members } = findTeam(teamId)
      const person = access.people.find((p) => p.email.toLowerCase() === email.toLowerCase())
      if (!person) {
        throw new ApiError(422, "validation_failed", "Ninguém com esse e-mail entrou na plataforma ainda.")
      }
      if (members.some((m) => m.userId === person.id)) {
        throw new ApiError(409, "conflict", "A pessoa já está no time.")
      }
      const member: TeamMember = { userId: person.id, name: person.name, email: person.email, role }
      members.push(member)
      return { ...member }
    },
    async setTeamMember(teamId, userId, role) {
      const member = findTeam(teamId).members.find((m) => m.userId === userId)
      if (!member) {
        throw new ApiError(404, "not_found", "Pessoa não encontrada.")
      }
      member.role = role
      delete member.fromGroup
      return { ...member }
    },
    async removeTeamMember(teamId, userId) {
      const t = findTeam(teamId)
      t.members = t.members.filter((m) => m.userId !== userId)
    },
    async listBlueprints() {
      return blueprints.map((b) => {
        settleRun(b.id)
        return judged(b.id)[0]?.status === "rejected" ? { ...b, attention: "rejected" } : b
      })
    },
    async getProductName() {
      return themes.find((t) => t.active)?.productName ?? ""
    },
    async listThemes() {
      return [...themes]
    },
    async installTheme(manifest) {
      let parsed: { name?: string; title?: string; version?: string }
      try {
        parsed = JSON.parse(manifest)
      } catch {
        throw new ApiError(400, "invalid_theme", "Tema inválido: JSON malformado.")
      }
      counter += 1
      const name = parsed.name ?? "tema"
      const theme: OrgTheme = {
        id: `thm-demo${counter}`,
        name,
        title: parsed.title ?? name,
        version: parsed.version ?? "",
        productName: "",
        active: false,
        createdAt: new Date(now()).toISOString(),
      }
      themes = [theme, ...themes]
      return { theme, ignored: [] }
    },
    async activateTheme(id) {
      themes = themes.map((t) => ({ ...t, active: t.id === id }))
    },
    async deleteTheme(id) {
      if (themes.find((t) => t.id === id)?.active) {
        throw new ApiError(409, "conflict", "O tema está ativo.")
      }
      themes = themes.filter((t) => t.id !== id)
    },
    themeCssUrl: () => "data:text/css,",
    async exportAudit({ format, from, before }) {
      const { items } = await this.listAudit()
      const rows = items.filter((e) => e.at >= from && e.at < before)
      const text =
        format === "jsonl"
          ? rows.map((e) => JSON.stringify(e))
          : ["timestamp,actor_name,action,target", ...rows.map((e) => [e.at, e.actor, e.action, e.target].join(","))]
      return new Blob([text.join("\n")])
    },
    async listAudit() {
      const at = new Date(t0 - 2_400_000).toISOString()
      const items = [
        {
          id: "aud-2",
          at,
          actor: "Dev Demonstração",
          action: "task.start",
          target: "tsk-demo1",
          detail: "empresa/api#128",
        },
        {
          id: "aud-4",
          at,
          actor: "Dev Demonstração",
          tokenName: "CI do projeto api",
          action: "sandbox.create",
          target: "sbx-api",
        },
        { id: "aud-3", at, actor: "Bia Campos", action: "agent.ask", target: "sbx-relatorio", detailHidden: true },
        { id: "aud-1", at, actor: "Dev Demonstração", action: "auth.login", target: "demo@localhost" },
      ]
      return { items, nextCursor: null }
    },
    async saveBlueprint(sandboxId, { name, description, teamId }) {
      const sbx = find(sandboxId)
      const base = blueprints.find((b) => b.id === sbx.blueprint) ?? DEMO_BLUEPRINTS[0]
      const team = teamId || sbx.originTeam
      counter += 1
      const saved: Blueprint = {
        ...base,
        id: `snap-demo${counter}`,
        name,
        description,
        source: "snapshot",
        teamId: team,
        private: !!team,
        can: verbs("blueprint", "delete edit view"),
      }
      blueprints.push(saved)
      return saved
    },
    async getBlueprintNetwork(id) {
      return networkOf(findBlueprint(id).id)
    },
    async setBlueprintNetwork(id, { hosts, revision }) {
      sameList(id, revision)
      networkLists.set(id, { hosts: [...new Set(hosts.map(demoHost))].sort(), revision: revision + 1 })
      return networkOf(id)
    },
    async clearBlueprintNetwork(id, revision) {
      sameList(id, revision)
      networkLists.delete(id)
    },
    async getBlueprint(id) {
      const b = findBlueprint(id)
      settleRun(id)
      const list = judged(id)
      const current = list.find((v) => v.status === "ready")
      return {
        ...b,
        version: current?.version,
        imageCheck: current?.imageCheck ?? demoCheck(findingsOf(id, ""), true, now()),
        latestVersion: list[0]?.version ?? 0,
        devcontainer: list[0]?.devcontainer ?? JSON.stringify({ name: b.name }, null, 2) + "\n",
        dockerfile: list[0]?.dockerfile ?? "",
        versions: list,
        editable: true,
        canBuild: true,
        baseImage: "remote-agents/sandbox:demo",
      }
    },
    async updateBlueprint(id, req) {
      findBlueprint(id)
      const list = versions.get(id) ?? []
      if (req.baseVersion !== (list[0]?.version ?? 0)) {
        throw new ApiError(409, "conflict", "O blueprint mudou desde que você abriu.")
      }
      const version: BlueprintVersion = {
        version: req.baseVersion + 1,
        devcontainer: req.devcontainer,
        dockerfile: req.dockerfile,
        status: upkeepOf(id).test ? "testing" : "ready",
        author: "Demonstração",
        createdAt: new Date(now()).toISOString(),
      }
      versions.set(id, [version, ...list])
      const active = runs.get(id)?.find((r) => !r.finishedAt)
      if (active) {
        replaceRun(
          id,
          { ...active, state: "canceled", error: "cancelada por uma edição", finishedAt: version.createdAt },
          "failed"
        )
      }
      if (version.status === "testing") openRun(id, version.version, "edit")
      return { version: judged(id)[0], warnings: [] }
    },
    async duplicateBlueprint(id) {
      const b = findBlueprint(id)
      counter += 1
      const copy: Blueprint = {
        ...b,
        id: `bp-demo${counter}`,
        name: `${b.name} (cópia)`,
        source: "snapshot",
        can: verbs("blueprint", "delete edit view"),
      }
      blueprints.push(copy)
      return copy
    },
    async restoreBlueprint(id) {
      findBlueprint(id)
      versions.delete(id)
    },
    async getUpkeep(id) {
      const current = judged(id).find((v) => v.status === "ready")
      const { name } = findBlueprint(id)
      const saved = id.startsWith("snap-")
      const { version = 0, devcontainer = JSON.stringify({ name }, null, 2) + "\n", dockerfile = "" } = current ?? {}
      const refreshable = !!dockerfile || saved
      return {
        ...upkeepOf(id),
        checks: checksOf(devcontainer),
        noRoom: limits.runningPerUser === 1 ? "person" : undefined,
        refreshable,
        saved,
        inForce: refreshable ? { version, devcontainer, dockerfile, digest: `v${version}` } : undefined,
      }
    },
    async setUpkeep(id, { test, refresh, cron, timeZone, onFix, workspace, repoUrl, branch, connectionId, assume }) {
      const before = await this.getUpkeep(id)
      if (refresh && !before.refreshable) {
        throw new ApiError(422, "upkeep_not_supported", "Este blueprint usa uma imagem pronta: não há o que refazer.")
      }
      if (refresh && workspace && (!before.saved || !repoUrl)) {
        throw new ApiError(400, "invalid_input", "Escolha o repositório de onde vem o código do workspace salvo.")
      }
      const lends = assume || refresh || before.responsible?.me || repoUrl !== ""
      const saved: BlueprintUpkeep = {
        ...before,
        test,
        refresh,
        onFix: refresh && onFix,
        workspace: refresh && workspace,
        ...(refresh && { cron, timeZone }),
        nextRunAt: refresh ? nextSunday(now()) : undefined,
        ...(lends && { repoUrl, branch, connectionId, responsible: me }),
      }
      upkeep.set(id, saved)
      return saved
    },
    async getSavedWorkspace(id) {
      if (!id.startsWith("snap-")) throw new ApiError(404, "not_found", "Este blueprint não guarda um workspace.")
      return { bytes: 1.8e9, shared: false }
    },
    async listRuns(id) {
      findBlueprint(id)
      settleRun(id)
      return (runs.get(id) ?? []).map((r) => ({ ...r, log: undefined }))
    },
    async getRun(id, runId) {
      const run = runs.get(id)?.find((r) => r.id === runId)
      if (!run) throw new ApiError(404, "not_found", "Rodada não encontrada.")
      return run
    },
    async startRun(id, kind) {
      findBlueprint(id)
      const current = judged(id).find((v) => v.status === "ready")
      if (kind === "test") return openRun(id, current?.version ?? 0, "manual")
      const list = versions.get(id) ?? []
      const { devcontainer = "", dockerfile = "" } = (await this.getUpkeep(id)).inForce ?? {}
      const version: BlueprintVersion = {
        ...(current ?? { devcontainer, dockerfile }),
        version: (list[0]?.version ?? 0) + 1,
        status: "testing",
        automatic: true,
        author: "Plataforma",
        createdAt: new Date(now()).toISOString(),
      }
      versions.set(id, [version, ...list])
      return openRun(id, version.version, "manual", kind)
    },
    async cancelRun(id, runId) {
      const run = await this.getRun(id, runId)
      if (run.finishedAt) throw new ApiError(409, "conflict", "Esta rodada já terminou.")
      const finishedAt = new Date(now()).toISOString()
      replaceRun(id, { ...run, state: "canceled", error: `cancelada por ${me.name}`, finishedAt }, "rejected")
    },
    async listImageFindings(id, version) {
      const found = versions.get(id)?.find((v) => v.version === version)
      return findingsOf(id, found?.dockerfile ?? "")
    },
    async scanBlueprint() {
      throw new ApiError(409, "conflict", "A imagem acabou de ser verificada. Tente de novo em alguns minutos.")
    },
    async listImageExceptions() {
      return structuredClone(exceptions)
    },
    async createImageException({ days, ...req }) {
      counter += 1
      const exception: ImageException = {
        ...req,
        id: `exc-demo${counter}`,
        author: "Dev Demonstração",
        createdAt: new Date(now()).toISOString(),
        expiresAt: new Date(now() + days * 86_400_000).toISOString(),
      }
      exceptions = [exception, ...exceptions]
      return exception
    },
    async revokeImageException(id) {
      const revoked = { revokedBy: "Dev Demonstração", revokedAt: new Date(now()).toISOString() }
      exceptions = exceptions.map((e) => (e.id === id ? { ...e, ...revoked } : e))
    },
    async getImageSecurity() {
      const base = demoCheck(findingsOf("", ""), true, now())
      return { signingKey, scanner: true, dbAt: base.dbAt, dbTriedAt: base.scannedAt, base, browser: base }
    },
    async rotateSigningKey(leaked) {
      signingKey = `SHA256:${btoa(`demo-${now()}`).padEnd(43, "A").slice(0, 43)}`
      return { key: signingKey, refused: leaked ? [...versions.values()].flat().length : 0 }
    },
    async getImageCleanup() {
      return cleanupView()
    },
    async setImageCleanup({ mode, compactHour, timeZone }) {
      cleanup = { ...cleanup, mode, disk: { ...cleanup.disk!, hour: compactHour, timeZone } }
      return cleanupView()
    },
    async deleteImageLeftover(ref) {
      const gone = cleanup.leftovers.find((l) => l.ref === ref)
      if (!gone) {
        throw new ApiError(404, "not_found", "A imagem não está na lista.")
      }
      const disk = { ...cleanup.disk!, pending: true, pendingBytes: cleanup.disk!.pendingBytes + gone.bytes }
      cleanup = { ...cleanup, disk, leftovers: cleanup.leftovers.filter((l) => l !== gone) }
    },
    async compactRegistry() {
      const lastAt = new Date(now()).toISOString()
      cleanup = { ...cleanup, disk: { ...cleanup.disk!, pending: false, pendingBytes: 0, lastAt } }
    },
    async listProposals() {
      return [...proposals]
    },
    async approveProposal(id) {
      const p = takeProposal(id)
      return this.saveBlueprint(p.sandboxId, { name: p.name, description: p.description })
    },
    async rejectProposal(id) {
      takeProposal(id)
    },
    async deleteBlueprint(id) {
      if ([...sandboxes.values()].some((s) => s.blueprint === id)) {
        throw new ApiError(409, "conflict", "Há sandboxes criadas a partir deste blueprint.")
      }
      const i = blueprints.findIndex((b) => b.id === id && b.source === "snapshot")
      if (i < 0) {
        throw new ApiError(404, "not_found", "Blueprint não encontrado.")
      }
      blueprints.splice(i, 1)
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
          s.suggestions = pendingSuggestions(sbx.id, s.name).length
          s.recording = recordings.active(sbx.id, s.name)
        }
        return info(sbx)
      })
    },
    async createSandbox(req) {
      if (req.blueprint !== "auto" && !blueprints.some((b) => b.id === req.blueprint)) {
        throw new ApiError(400, "invalid_request", "Blueprint inexistente.")
      }
      checkRepo(req.repoUrl, req.teamId, req.connectionId)
      if (await blockedBudget(req.teamId)) {
        throw new ApiError(409, "team_budget_reached", "o time atingiu o orçamento do mês")
      }
      takeSlot()
      counter += 1
      const id = `sbx-demo${counter}`
      const connectionId = bindConnection(req.connectionId, req.repoUrl, req.teamId)
      const accountTeam = connectionId ? findConnection(connectionId).teamId : undefined
      sandboxes.set(id, {
        id,
        title: req.title,
        blueprint: req.blueprint,
        repoUrl: req.repoUrl ?? "",
        branch: req.branch ?? "",
        saveWip: req.saveWip,
        connectionId,
        originTeam: accountTeam,
        accountTeam,
        state: "provisioning",
        sessions: [],
        teamId: req.teamId,
        size: req.size,
      })
      if (req.prompt) {
        const suggested = req.playbookId ? (await profiles.getProfileItem(req.playbookId)).playbook?.agent : undefined
        prompts.set(id, { text: req.prompt, agent: suggested })
      }
      countPlaybook(req.playbookId)
      return info(find(id))
    },
    async suspendSandbox(id) {
      const suspending = transition(id, ["running"], "suspending")
      find(id).suspendedAt = now()
      return suspending
    },
    async resumeSandbox(id) {
      takeSlot()
      const resuming = transition(id, ["suspended", "failed"], "resuming")
      const sbx = find(id)
      sbx.lastError = sbx.loss && "O ambiente foi recriado: o que estava instalado fora do workspace se perdeu."
      sbx.loss = undefined
      return resuming
    },
    async deleteSandbox(id) {
      find(id)
      sandboxes.delete(id)
    },
    async createSession(sandboxId, name, agent, { withPrompt, prompt, playbookId } = {}) {
      const sbx = find(sandboxId)
      const finalName = name || `s${sbx.sessions.length + 1}`
      if (sbx.sessions.some((s) => s.name === finalName)) {
        throw new ApiError(409, "session_exists", `Já existe uma sessão "${finalName}".`)
      }
      const first = withPrompt ? prompts.get(sandboxId)?.text : prompt
      if (withPrompt) prompts.delete(sandboxId)
      countPlaybook(playbookId)
      const t = now()
      sbx.sessions.push({
        ...demoSession(finalName, t, 0, 0),
        preview: [`$ ${agent ?? "claude"}`],
        script: [`$ ${agent ?? "claude"}`, agent === "opencode" ? "OpenCode" : "Claude Code", `> ${first ?? ""}`],
      })
      return { name: finalName }
    },
    async killSession(sandboxId, name) {
      const sbx = find(sandboxId)
      sbx.sessions = sbx.sessions.filter((s) => s.name !== name)
      shares.delete(`${sandboxId}/${name}`)
    },
    async listConnections() {
      return structuredClone(connections.filter((c) => !c.teamId))
    },
    async listTeamAccounts(teamId) {
      return structuredClone({
        rules: teamAccountRules(teamId),
        items: connections.filter((c) => c.teamId === teamId),
      })
    },
    async getConnectionOptions() {
      return {
        items: (["gitlab", "github"] as const).map((provider) => ({
          provider,
          name: SCM[provider].name,
          baseUrl: `https://${provider}.com`,
        })),
        apps: structuredClone(codeApps),
        tokensOff: !!organization.policy.personalTokensOff,
      }
    },
    // A demonstração não tem para onde mandar a pessoa: volta a ela mesma, já
    // autorizada. A página recarrega e esquece tudo, então o id leva a conta.
    async startAuthorization(req) {
      const c = "connectionId" in req ? findConnection(req.connectionId) : undefined
      const app = "appId" in req ? codeApps.find((a) => a.id === req.appId) : c && appAt(c)
      if (!app) throw new ApiError(422, "invalid_input", "Este servidor não tem uma aplicação cadastrada.")
      const { provider, baseUrl } = app
      const account = c ?? { ...req, provider, baseUrl, username: "dev-demonstracao" }
      return { url: `?${new URLSearchParams({ connection: JSON.stringify(account) })}` }
    },
    async getAuthorization(id) {
      let given: Partial<TeamAccount> = {}
      try {
        given = JSON.parse(id) as Partial<TeamAccount>
      } catch {
        // Um endereço escrito à mão.
      }
      const { provider, baseUrl, username } = given
      if (!provider || !baseUrl || !username) {
        throw new ApiError(410, "authorization_expired", "Esta autorização venceu ou já foi usada; comece de novo.")
      }
      const at = new Date(now()).toISOString()
      const connection: TeamAccount = {
        id: given.id ?? "con-autorizada",
        provider,
        baseUrl,
        username,
        name: given.name || `${username} em ${hostOf(baseUrl)}`,
        scopes: given.scopes ?? [],
        default: true,
        repositories: given.repositories ?? ALL_REPOS,
        auth: "oauth",
        createdAt: given.createdAt ?? at,
        updatedAt: at,
      }
      connections = [...connections.filter((c) => c.id !== connection.id), connection]
      return { state: "connected", connection: structuredClone(connection) }
    },
    confirmAuthorization(id) {
      return this.getAuthorization(id)
    },
    async cancelAuthorization() {},
    async listCodeApps() {
      return {
        items: codeApps.map((a) => ({
          ...a,
          accounts: connections.filter((c) => byApp(c) && appAt(c) === a).length,
        })),
        callbackUrl: `${window.location.origin}/api/auth/connection`,
      }
    },
    async createCodeApp({ provider, baseUrl, clientId, slug: written, privateKey }) {
      const slug = privateKey ? "acme-agentes" : written
      counter += 1
      const address = baseUrl || `https://${provider}.com`
      if (appAt({ provider, baseUrl: address })) {
        throw new ApiError(409, "conflict", `${hostOf(address)} já tem uma aplicação; apague-a para cadastrar outra.`)
      }
      const app: CodeApp = {
        id: `app-demo${counter}`,
        provider,
        baseUrl: address,
        clientId,
        accounts: 0,
        hasKey: !!privateKey,
        ...(slug && { slug, installUrl: `${address}/apps/${slug}/installations/new` }),
      }
      codeApps.push(app)
      return { ...app }
    },
    async updateCodeApp(id, { slug: written, privateKey }) {
      const app = codeApps.find((a) => a.id === id)
      if (!app) throw new ApiError(404, "not_found", "Aplicação não encontrada.")
      const slug = privateKey ? "acme-agentes" : written
      if (privateKey) app.hasKey = true
      if (slug !== undefined) {
        Object.assign(app, { slug, installUrl: slug ? `${app.baseUrl}/apps/${slug}/installations/new` : undefined })
      }
      return { ...app }
    },
    async deleteCodeApp(id) {
      const app = codeApps.find((a) => a.id === id)
      connections.filter((c) => byApp(c) && appAt(c) === app).forEach((c) => (c.reconnect = "app_gone"))
      codeApps = codeApps.filter((a) => a !== app)
    },
    async createConnection(
      { provider, token, name, baseUrl, scopes = [], default: preferred = false, repositories },
      teamId
    ) {
      if (organization.policy.personalTokensOff && !teamId) {
        throw new ApiError(409, "personal_tokens_off", "A organização não aceita mais tokens pessoais.")
      }
      checkToken(provider, token)
      counter += 1
      const address = baseUrl || `https://${provider}.com`
      const others = connectionsAt(address, teamId)
      const base = teamId ? "acme-bot" : "dev-demonstracao"
      const username = others.length > 0 ? `${base}-${others.length + 1}` : base
      const at = new Date(now()).toISOString()
      const created: TeamAccount = {
        id: `con-demo${counter}`,
        ...(teamId && { teamId, createdBy: "Dev Demonstração" }),
        provider,
        name: name || `${username} em ${hostOf(address)}`,
        baseUrl: address,
        username,
        scopes,
        default: preferred || others.length === 0,
        repositories,
        createdAt: at,
        updatedAt: at,
      }
      if (created.default) others.forEach((c) => (c.default = false))
      connections.push(created)
      return { ...created }
    },
    async listTeamInstallations() {
      return {
        items: codeApps
          .filter((a) => a.hasKey)
          .map(({ id, provider, baseUrl, installUrl }) => ({
            id,
            provider,
            baseUrl,
            installUrl,
            connected: true,
            installations: installations.map(({ id, account, suspended }) => ({ id, account, suspended })),
          })),
      }
    },
    async listInstallationRepositories(_teamId, { appId, installationId }) {
      return { items: [...installed(appId, installationId).place.repos], more: false }
    },
    async installTeamAccount(teamId, { appId, installationId, name, scopes = [], default: preferred, repositories }) {
      const { app } = installed(appId, installationId)
      const others = connectionsAt(app.baseUrl, teamId)
      const username = `${app.slug}[bot]`
      if (others.some((c) => c.username === username)) {
        throw new ApiError(409, "conflict", `@${username} já está neste time.`)
      }
      counter += 1
      const at = new Date(now()).toISOString()
      const created: TeamAccount = {
        id: `con-demo${counter}`,
        teamId,
        createdBy: "Dev Demonstração",
        provider: app.provider,
        name: name || `${username} em ${hostOf(app.baseUrl)}`,
        baseUrl: app.baseUrl,
        username,
        scopes,
        default: !!preferred || others.length === 0,
        repositories: { all: false, only: [...repositories.only] },
        auth: "installation",
        installationId,
        createdAt: at,
        updatedAt: at,
      }
      if (created.default) others.forEach((c) => (c.default = false))
      connections.push(created)
      return { ...created }
    },
    async reinstallTeamAccount(_teamId, id, { appId, installationId, repositories, confirm }) {
      const { app } = installed(appId, installationId)
      const c = findConnection(id)
      const username = `${app.slug}[bot]`
      if (c.username !== username && !confirm) {
        throw new ApiError(409, "identity_change", `A conta passaria de @${c.username} a @${username}.`)
      }
      const rule = changeRule(c.repositories, repositories)
      delete c.reconnect
      Object.assign(c, {
        username,
        repositories: rule,
        auth: "installation",
        installationId,
        updatedAt: new Date(now()).toISOString(),
      })
      return { ...c }
    },
    async updateConnection(id, { token, confirm, repositories, ...change }) {
      const c = findConnection(id)
      const rule = repositories ? changeRule(c.repositories, repositories) : c.repositories
      if (token) checkToken(c.provider, token)
      if (change.baseUrl && hostOf(change.baseUrl) !== hostOf(c.baseUrl) && !confirm) {
        throw new ApiError(409, "identity_change", `A conta passaria a ser @${c.username} em ${change.baseUrl}.`)
      }
      if (change.default) connectionsAt(c.baseUrl, c.teamId).forEach((other) => (other.default = false))
      if (token) Object.assign(c, { auth: "token", installationId: undefined, reconnect: undefined })
      Object.assign(c, change, { repositories: rule, updatedAt: new Date(now()).toISOString() })
      return { ...c }
    },
    async deleteConnection(id) {
      const { auth, reconnect } = findConnection(id)
      connections = connections.filter((c) => c.id !== id)
      return { revocation: auth !== "oauth" ? "manual" : reconnect ? "failed" : "revoked" }
    },
    async getConnectionPermissions(id) {
      return findConnection(id).provider === "gitlab" ? demoGitLabToken : demoGitHubToken
    },
    async getConnectionUsage(id) {
      const { teamId } = findConnection(id)
      const uses = (r: { connectionId?: string; repoUrl: string; teamId?: string }) =>
        r.repoUrl !== "" && (r.connectionId || matchConnection(r.repoUrl, r.teamId).connectionId) === id
      const own = teamId ? { owner: "Dev Demonstração" } : {}
      return {
        sandboxes: [...sandboxes.values()]
          .filter((s) => (teamId ? s.teamId === teamId : !s.owner) && uses(s))
          .map((s) => ({
            id: s.id,
            title: s.title ?? "",
            repoUrl: s.repoUrl,
            ...(teamId && { owner: s.owner?.name ?? "Dev Demonstração" }),
          })),
        triggers: [
          ...triggers
            .filter(uses)
            .map((t) => ({ id: t.id, name: t.name, repoUrl: t.repoUrl, schedule: false, ...own })),
          ...schedules
            .filter(uses)
            .map((s) => ({ id: s.id, name: s.name, repoUrl: s.repoUrl, schedule: true, ...own })),
        ],
      }
    },
    async getConnectionImpact(id, rule) {
      const from = findConnection(id).repositories
      const usage = await this.getConnectionUsage(id)
      const stops = ({ repoUrl }: { repoUrl: string }) => allowsRepo(from, repoUrl) && !allowsRepo(rule, repoUrl)
      return { sandboxes: usage.sandboxes.filter(stops), triggers: usage.triggers.filter(stops) }
    },
    async searchRepositories(connectionId, { term, page, teamId }) {
      const { baseUrl } = findConnection(connectionId)
      const found = DEMO_REPOS.filter((path) => path.includes(term.trim().toLowerCase()))
      const from = (page - 1) * DEMO_REPO_PAGE
      return {
        items: found.slice(from, from + DEMO_REPO_PAGE).map((path) => {
          const url = `${baseUrl}/${path}`
          return { name: repoName(url), url, allowed: blockedBy(url, teamId, connectionId) === "" }
        }),
        nextPage: from + DEMO_REPO_PAGE < found.length ? page + 1 : null,
      }
    },
    async matchConnection(repoUrl, { teamId, connectionId, ...use } = {}) {
      return structuredClone({
        ...matchConnection(repoUrl, teamId, use),
        blocked: blockedBy(repoUrl, teamId, connectionId),
      })
    },
    async setSandboxConnection(id, connectionId) {
      const sbx = find(id)
      const { id: chosen, teamId } = findConnection(connectionId)
      sbx.connectionId = chosen
      // O que o time leu continua dele, mesmo que a conta mude de novo.
      if (teamId) sbx.originTeam = sbx.accountTeam = teamId
    },
    async getNotifications() {
      return { googleChat }
    },
    async connectGoogleChat(url) {
      if (!url.trim().startsWith("https://chat.googleapis.com/v1/spaces/")) {
        throw new ApiError(422, "validation_failed", "Use o endereço do webhook de um espaço do Google Chat.")
      }
      googleChat = true
    },
    async disconnectGoogleChat() {
      googleChat = false
    },
    async listChatChannels() {
      return structuredClone(chatChannels)
    },
    async setChatChannel(service, { enabled, secrets = {} }) {
      const c = chatChannel(service)
      if (!c.configured && Object.keys(secrets).length === 0) {
        throw new ApiError(422, "validation_failed", "faltam os segredos do canal")
      }
      Object.assign(c, { enabled, configured: true, app: c.app ?? "agentes (Acme)" })
    },
    async testChatChannel() {},
    async deleteChatChannel(service) {
      Object.assign(chatChannel(service), { enabled: false, configured: false, app: undefined, people: 0 })
      chatLinks.delete(service)
    },
    async listChatAccounts() {
      return {
        content: !!organization.policy.sharing?.chatContent,
        items: chatChannels
          .filter((c) => c.enabled || chatLinks.has(c.service))
          .map(({ service, name, app = "" }) => ({
            service,
            name,
            app,
            linked: chatLinks.has(service),
            linkedAt: chatLinks.get(service),
            ...(chatLinks.has(service) && (service === "slack" ? { id: "U0DEMO123" } : { id: "104729", as: "Você" })),
          })),
      }
    },
    /** Sem um chat de verdade, a conta se liga sozinha pouco depois. */
    async createChatCode(service) {
      setTimeout(() => chatLinks.set(service, new Date(now()).toISOString()), 8_000)
      return { code: "K7QFM-2XWPA", expiresAt: new Date(now() + 10 * 60_000).toISOString() }
    },
    async unlinkChatAccount(service) {
      chatLinks.delete(service)
    },
    async listSchedules() {
      return schedules.map((s) => ({ ...s, ...triggerState(s) }))
    },
    async saveSchedule(id, req) {
      checkRepo(req.repoUrl, req.teamId, req.connectionId)
      counter += 1
      const old = schedules.find((s) => s.id === id)
      const pinned = req.playbook && (await pinPlaybook(req.playbook))
      // Sem dizer nada do playbook e com as mesmas instruções, ele fica.
      const kept = !pinned && old?.playbook && old.instructions === req.instructions ? old : undefined
      const saved: Schedule = {
        ...(old ?? {
          id: `trg-demo${counter}`,
          lastEvent: "",
          lastEventAt: null,
          blocked: "",
          ownerId: "demo",
          can: TRIGGER_CAN,
        }),
        ...req,
        instructions: pinned?.instructions ?? req.instructions,
        playbook: pinned?.playbook ?? kept?.playbook,
        playbookContent: pinned?.playbook.content ?? kept?.playbookContent,
        variables: req.variables ?? old?.variables ?? { mode: "none" },
        connectionId:
          req.connectionId ||
          (old?.repoUrl === req.repoUrl
            ? old.connectionId
            : bindConnection("", req.repoUrl, req.teamId, { unattended: true, existing: !!old })),
        nextRunAt: req.paused ? null : new Date(now() + 3600_000).toISOString(),
      }
      schedules = old ? schedules.map((s) => (s.id === id ? saved : s)) : [...schedules, saved]
      return { ...saved }
    },
    async runSchedule(id) {
      const schedule = schedules.find((s) => s.id === id)
      if (!schedule) throw new ApiError(404, "not_found", "Tarefa agendada não encontrada.")
      Object.assign(schedule, { lastEvent: "execução iniciada", lastEventAt: new Date(now()).toISOString() })
    },
    async deleteSchedule(id) {
      schedules = schedules.filter((s) => s.id !== id)
    },
    async listTriggers() {
      return triggers.map((t) => ({
        ...t,
        secret: undefined,
        ...triggerState(t),
      }))
    },
    async createTrigger(req) {
      checkRepo(req.repoUrl, req.teamId, req.connectionId)
      const connectionId = bindConnection(req.connectionId, req.repoUrl, req.teamId, { unattended: true })
      if (!req.source) checkCommanders({ ...req, connectionId, allowedUsers: req.allowedUsers ?? [] })
      const pinned = req.playbook && (await pinPlaybook(req.playbook))
      counter += 1
      const provider = req.source ?? repoProvider(req.repoUrl, connections)
      const trigger: Trigger = {
        id: `trg-demo${counter}`,
        provider,
        repoUrl: req.repoUrl,
        connectionId,
        name: req.name ?? "",
        label: req.source ? "" : req.label || "agent",
        blueprint: req.blueprint,
        agent: req.agent ?? "",
        warm: 0,
        permissionMode: req.permissionMode || "bypassPermissions",
        allowedUsers: req.allowedUsers ?? [],
        instructions: pinned?.instructions ?? req.instructions ?? "",
        playbook: pinned?.playbook ?? null,
        listen: req.listen ?? "task",
        mention: req.listen === "mention" ? req.mention || "/agent" : "",
        ownerId: "demo",
        teamId: req.teamId,
        can: TRIGGER_CAN,
        webhookUrl: `https://agents.empresa/api/hooks/${req.source ? "events" : provider}/trg-demo${counter}`,
        blocked: "",
        lastEvent: "",
        lastEventAt: null,
        flow: null,
        flowError: "",
        review: req.source ? null : (req.review ?? null),
        fix: req.source ? null : (req.fix ?? null),
        waitDays: req.waitDays ?? 35,
        prints: req.source ? null : (req.prints ?? null),
        variables: req.variables ?? { mode: "none" },
        createdAt: new Date(now()).toISOString(),
      }
      triggers.push(trigger)
      return { ...trigger, ...triggerState(trigger), secret: "segredo-de-demonstracao" }
    },
    async getTriggerWebhook(id) {
      const trigger = findTrigger(id)
      return { ...trigger, secret: "segredo-de-demonstracao" }
    },
    async listReviews(id) {
      const { repoUrl, review } = findTrigger(id)
      return review ? demoReviews(repoUrl, now()) : []
    },
    async updateTrigger(id, { reviewOff, fixOff, printsOff, playbook, ...patch }) {
      const trigger = findTrigger(id)
      const pinned = playbook ? await pinPlaybook(playbook) : patch.instructions !== undefined && { playbook: null }
      if (!isTool(trigger.provider)) checkCommanders({ ...trigger, ...patch })
      Object.assign(
        trigger,
        patch,
        pinned,
        reviewOff && { review: null },
        fixOff && { fix: null },
        printsOff && { prints: null }
      )
      trigger.mention = trigger.listen === "mention" ? trigger.mention || "/agent" : ""
      return { ...trigger, ...triggerState(trigger) }
    },
    async listMemories() {
      return { enabled: memoryEnabled, items: memories.map((m) => ({ ...m, content: undefined })) }
    },
    async setMemoryEnabled(enabled) {
      memoryEnabled = enabled
    },
    async getMemory(id) {
      return { ...findMemory(id) }
    },
    async createMemory({ repoUrl, ...text }) {
      counter += 1
      const at = new Date(now()).toISOString()
      const repo = (repoUrl ?? "").replace(/^https:\/\//, "").replace(/\.git$/, "")
      const note: Memory = {
        ...text,
        ownerId: "demo",
        can: MEMORY_CAN,
        id: `mem-demo${counter}`,
        repo,
        byAgent: false,
        createdAt: at,
        updatedAt: at,
      }
      memories = [note, ...memories]
      return note
    },
    async updateMemory(id, text) {
      const note = { ...findMemory(id), ...text, byAgent: false, updatedAt: new Date(now()).toISOString() }
      memories = memories.map((m) => (m.id === id ? note : m))
      return note
    },
    async deleteMemory(id) {
      findMemory(id)
      memories = memories.filter((m) => m.id !== id)
    },
    async deleteTrigger(id) {
      const i = triggers.findIndex((t) => t.id === id)
      if (i >= 0) triggers.splice(i, 1)
    },
    async renameSandbox(id, title) {
      find(id).title = title
    },
    async keepSandbox(id, { size, pinned, keepOnSeconds }) {
      const sbx = find(id)
      if (pinned && [...sandboxes.values()].filter((s) => s.pinned && s !== sbx).length >= limits.pinnedPerUser) {
        throw new ApiError(409, "conflict", `Cada pessoa pode fixar até ${limits.pinnedPerUser} sandboxes.`)
      }
      if (size !== undefined) sbx.size = size || undefined
      if (pinned !== undefined) sbx.pinned = pinned
      if (keepOnSeconds !== undefined) sbx.keepOnUntil = keepOnSeconds ? now() + keepOnSeconds * 1000 : undefined
    },
    async getChanges(sandboxId) {
      find(sandboxId)
      const ago = (minutes: number) => new Date(t0 - minutes * 60_000).toISOString()
      return {
        repo: true,
        branch: "fix/login-timeout",
        sent: "3f2a7c1e9b04d5f6a7b8c9d0e1f2a3b4c5d6e7f8",
        origin: find(sandboxId).repoUrl,
        base: "origin/main",
        commits: [{ hash: "3f2a7c1e9b", at: ago(12), subject: "Aumenta o tempo limite do login" }],
        files: [
          { path: "src/auth/login.ts", status: "modified", added: 4, removed: 1 },
          { path: "src/auth/login.test.ts", status: "untracked", added: 12, removed: 0 },
        ],
        activity: [
          {
            at: ago(30),
            session: "principal",
            kind: "prompt",
            detail: "O login expira rápido demais; ajuste o tempo limite.",
          },
          {
            at: ago(25),
            session: "principal",
            kind: "edit",
            tool: "Edit",
            detail: "/home/dev/workspace/src/auth/login.ts",
          },
          { at: ago(20), session: "principal", kind: "command", tool: "Bash", detail: "npm test -- login" },
          { at: ago(10), session: "principal", kind: "done", detail: "Ajustei o tempo limite e os testes passam." },
        ],
        unsent: { commits: 0, files: 1, stashes: 0 },
      }
    },
    async listPrints(sandboxId) {
      find(sandboxId)
      return prints.filter((p) => p.sandboxId === sandboxId).map((p) => ({ ...p }))
    },
    printUrl: demoPrintUrl,
    printThumbUrl: demoPrintUrl,
    async getTriggerPrintAudience() {
      return { audience: "public" as const }
    },
    async getPrintAudience() {
      return { audience: "public" as const }
    },
    async getPrintTargets(sandboxId) {
      return demoPrintTargets(find(sandboxId).repoUrl)
    },
    async publishPrint(print, { number }) {
      const target = demoPrintTargets(find(print.sandboxId).repoUrl).targets.find((t) => t.number === number)
      const stored = prints.find((p) => p.id === print.id)
      if (!target || !stored) {
        throw new ApiError(409, "conflict", "Esse MR não está mais aberto.")
      }
      const post = { ref: target.ref, url: target.url, byAgent: false, createdAt: new Date(now()).toISOString() }
      stored.posts = [post, ...stored.posts]
      return post
    },
    async deletePrint(print) {
      prints = prints.filter((p) => p.id !== print.id)
    },
    async getFileDiff(sandboxId, path) {
      find(sandboxId)
      return { path, patch: demoPatch(path) }
    },
    async getWork(sandboxId) {
      const ago = (minutes: number) => new Date(t0 - minutes * 60_000).toISOString()
      const entry = (id: number, minutes: number, action: string, detail = "") => ({
        id: `aud-${id}`,
        at: ago(minutes),
        actorId: "demo",
        actor: "Dev Demonstração",
        action,
        target: sandboxId,
        detail,
      })
      if (sandboxId !== "sbx-api") return { links: [], activity: [entry(1, 90, "sandbox.create")] }
      const [task] = tasks
      const link = { session: "", origin: false, state: "" as const }
      return {
        links: [
          {
            ...link,
            kind: "issue",
            source: "gitlab",
            ref: `${task.project}#${task.issueIid}`,
            title: task.title,
            url: task.issueUrl,
            session: task.session,
            origin: true,
            createdAt: task.createdAt,
          },
          {
            ...link,
            kind: "change",
            source: "gitlab",
            ref: "!42",
            title: "Corrige o login com senha expirada",
            url: "https://gitlab.com/empresa/api/-/merge_requests/42",
            state: "open",
            createdAt: ago(12),
          },
          {
            ...link,
            kind: "issue",
            source: "Jira",
            ref: "AUTH-45",
            title: "Clientes não conseguem renovar a senha",
            url: "https://jira.exemplo.com/browse/AUTH-45",
            createdAt: ago(30),
          },
        ],
        activity: [
          entry(6, 3, "task.instruction", "bia: cubra também o caso da senha vazia"),
          entry(5, 12, "merge_request.create", "https://gitlab.com/empresa/api/-/merge_requests/42"),
          entry(4, 13, "git.push"),
          entry(3, 38, "task.comment", "empresa/api#128"),
          entry(2, 40, "task.start", "empresa/api#128 por bia"),
          entry(1, 41, "sandbox.create", "blueprint=linux-claude"),
        ],
      }
    },
    async listBoards(id) {
      return demoBoards(findTrigger(id).repoUrl)
    },
    async checkFlow(id) {
      const { provider, teamId = "" } = findTrigger(id)
      const { boardMovers } = demoPolicy(limits, organization.policy, teams.get(teamId)?.team.policy)
      const polled = provider === "github"
      return { problems: [], warnings: [], queued: 3, polled, moversAllowed: boardMovers.value }
    },
    async setFlow(id, { boardId, stages, anyMover = false }) {
      const trigger = findTrigger(id)
      const board = demoBoards(trigger.repoUrl).find((b) => b.id === boardId)
      if (!board) throw new ApiError(422, "validation_failed", "Escolha o quadro.")
      const chosen = Object.entries(stages).flatMap(([stage, column]) => {
        const found = board.columns.find((c) => c.id === column)
        return found ? [[stage, found]] : []
      })
      trigger.flow = {
        boardId,
        boardName: board.name,
        boardUrl: board.url,
        stages: Object.fromEntries(chosen),
        anyMover,
      }
      return { ...trigger, ...triggerState(trigger) }
    },
    async clearFlow(id) {
      const trigger = Object.assign(findTrigger(id), { flow: null, flowError: "" })
      return { ...trigger, ...triggerState(trigger) }
    },
    async listTasks() {
      return { items: tasks, nextCursor: null }
    },
    ...demoQueue(now),
    ...demoSplits(now),
    async createMergeRequest(sandboxId) {
      const repo = find(sandboxId).repoUrl.replace(/\.git$/, "")
      const path = repoProvider(repo, connections) === "github" ? "pull" : "-/merge_requests"
      return { iid: 42, webUrl: `${repo}/${path}/42` }
    },
    async getSessionShares(sandboxId, session) {
      const policy = sharingPolicyOf(find(sandboxId))
      return {
        policy,
        shares: sessionShares(sandboxId, session).map(toShare),
        suggestions: pendingSuggestions(sandboxId, session),
        attachmentsOutdated: false,
        ports: find(sandboxId).ports ?? [],
      }
    },
    async shareSession(sandboxId, session, req) {
      const policy = sharingPolicyOf(find(sandboxId))
      if (!policy.watch.value) {
        throw new ApiError(403, "forbidden", "a organização ou o time não deixa compartilhar sessões")
      }
      if (req.level === "suggest" && !policy.suggest.value) {
        throw new ApiError(
          403,
          "suggest_not_allowed",
          "a organização ou o time não deixa sugerir em sessões compartilhadas"
        )
      }
      const colleagues = myTeams().flatMap(({ id }) => findTeam(id).members.map((m) => ({ ...m, teamId: id })))
      const guests = colleagues.filter(
        (m) => m.userId !== "demo" && ("teamId" in req ? m.teamId === req.teamId : m.email === req.email.toLowerCase())
      )
      if (guests.length === 0) {
        throw new ApiError(
          422,
          "validation_failed",
          "não é possível compartilhar com este e-mail; confira se a pessoa já entrou na plataforma e divide um time com você"
        )
      }
      const current = sessionShares(sandboxId, session)
      const kept = req.seconds === undefined && current.find((s) => s.userId === guests[0].userId)
      if (req.seconds === undefined && !kept) {
        throw new ApiError(
          422,
          "validation_failed",
          "a pessoa não tem um convite em vigor; diga por quanto tempo vale um novo"
        )
      }
      const expiresAt = kept ? kept.expiresAt : new Date(now() + (req.seconds ?? 0) * 1000).toISOString()
      return guests.map(({ userId, name, email, teamId }) => {
        let share = current.find((s) => s.userId === userId)
        if (!share) {
          counter += 1
          share = {
            id: `shrdemo${counter}`,
            userId,
            name,
            email,
            teamId,
            level: "watch",
            byName: "email" in req,
            changes: false,
            attachments: false,
            expiresAt,
            watching: false,
            since: now(),
          }
          current.push(share)
        }
        share.expiresAt = expiresAt
        share.level = req.level ?? "watch"
        return toShare(share)
      })
    },
    async setShareAccess(sandboxId, session, { changes, attachments, previewPort, ...to }) {
      const policy = sharingPolicyOf(find(sandboxId))
      const chosen = sessionShares(sandboxId, session).filter((s) =>
        "shareId" in to ? s.id === to.shareId : !s.byName && s.teamId === to.teamId
      )
      if (chosen.length === 0) throw new ApiError(404, "not_found", "não encontrado")
      const change = (what: object) => chosen.forEach((s) => Object.assign(s, what))
      if (changes === false) change({ changes })
      if (attachments === false) change({ attachments })
      if (previewPort === 0) change({ previewPort: undefined })
      if (
        (changes && !policy.changes.value) ||
        (attachments && !policy.attachments.value) ||
        (previewPort && !policy.preview.value)
      ) {
        throw new ApiError(403, "access_not_offered", "a organização ou o time não deixa mostrar isto")
      }
      if (changes) change({ changes })
      if (attachments) change({ attachments })
      if (previewPort) change({ previewPort })
    },
    async stopSharing(sandboxId, session) {
      shares.delete(`${sandboxId}/${session}`)
    },
    async stopShare(sandboxId, shareId) {
      for (const [key, list] of shares) {
        if (key.startsWith(`${sandboxId}/`)) {
          shares.set(
            key,
            list.filter((s) => s.id !== shareId)
          )
        }
      }
    },
    async giveControl(sandboxId, shareId, seconds) {
      const share = shareOf(sandboxId, shareId)
      if (!share) throw new ApiError(404, "not_found", "não encontrado")
      if (!sharingPolicyOf(find(sandboxId)).drive.value) {
        throw new ApiError(403, "drive_not_allowed", "a organização ou o time não deixa dar o controle de uma sessão")
      }
      ownerSeen = now()
      share.control = { expiresAt: new Date(now() + seconds * 1000).toISOString(), connected: false }
      return { ...share.control }
    },
    async takeControl(sandboxId, shareId) {
      delete shareOf(sandboxId, shareId)?.control
    },
    async returnControl() {
      demoControl = undefined
    },
    async listSharedSessions() {
      return [
        {
          id: "shrdemo",
          sandboxTitle: "Relatório mensal em CSV",
          session: "relatorio",
          ownerName: "Bia Campos",
          expiresAt: new Date(t0 + 2 * 3_600_000).toISOString(),
          canSuggest: true,
          canSeeChanges: true,
          canSeeAttachments: true,
          previewPort: 3000,
          previewUp: true,
          recording: false,
          ...(demoControl && Date.parse(demoControl) > now() && { controlUntil: demoControl }),
        },
      ]
    },
    async getSharedChanges() {
      return {
        repo: true,
        branch: "feat/relatorio-csv",
        base: "origin/main",
        commits: [
          { hash: "9d1c4b7a20", at: new Date(t0 - 18 * 60_000).toISOString(), subject: "Exporta o relatório em CSV" },
        ],
        files: [
          { path: "src/relatorio/exportar.ts", status: "modified", added: 4, removed: 1 },
          { path: "src/relatorio/exportar.test.ts", status: "added", added: 31, removed: 0 },
        ],
        activity: [],
      }
    },
    async getSharedFileDiff(_shareId, path) {
      return { path, patch: demoPatch(path) }
    },
    async openSharedPreview(shareId) {
      return { url: `about:blank#${shareId}-3000` }
    },
    async listSharedAttachments() {
      const ago = (minutes: number) => new Date(t0 - minutes * 60_000).toISOString()
      return [
        { id: "print-20261222-101500.png", name: "print-20261222-101500.png", size: 184_320, at: ago(12) },
        { id: "modelo-do-relatorio.csv", name: "modelo-do-relatorio.csv", size: 2_140, at: ago(41) },
      ]
    },
    async downloadSharedAttachment(_shareId, id) {
      return new Blob([`Arquivo de demonstração: ${id}\n`], { type: "application/octet-stream" })
    },
    async getHandoff(sandboxId) {
      const policy = sharingPolicyOf(find(sandboxId))
      return {
        policy,
        blocked: policy.handoff.value
          ? undefined
          : `${policy.handoff.origin === "team" ? "O time" : "A organização"} não deixa passar o trabalho adiante.`,
        offer: structuredClone(handoffs.get(sandboxId)),
      }
    },
    async offerHandoff(sandboxId, req) {
      const to = [...teams.values()].flatMap((t) => t.members).find((m) => m.email === req.email && m.userId !== "demo")
      if (!to) {
        throw new ApiError(422, "validation_failed", "não é possível passar o trabalho a este e-mail")
      }
      if (!req.leaveUnsent) {
        throw new ApiError(409, "unsent_work", "há trabalho que só existe nesta sandbox e não vai")
      }
      counter += 1
      const offer: HandoffOffer = {
        id: `hof-demo${counter}`,
        name: to.name,
        email: to.email,
        branch: req.branch,
        commit: req.commit,
        createdAt: new Date(now()).toISOString(),
        expiresAt: new Date(now() + 7 * 86_400_000).toISOString(),
      }
      handoffs.set(sandboxId, offer)
      return structuredClone(offer)
    },
    async cancelHandoff(sandboxId) {
      handoffs.delete(sandboxId)
    },
    async listHandoffs() {
      return structuredClone(offered)
    },
    async acceptHandoff(id, { blueprint = "auto", ...choices }) {
      const { title, repoUrl, branch, ownerName, summary } = takeOffer(id)
      const made = await api.createSandbox({ ...choices, blueprint, title, repoUrl, branch })
      briefs.set(made.id, { fromName: ownerName, text: summary, createdAt: new Date(now()).toISOString() })
      offered = offered.filter((h) => h.id !== id)
      return made
    },
    async refuseHandoff(id) {
      takeOffer(id)
      offered = offered.filter((h) => h.id !== id)
    },
    async getSandboxPrompt(sandboxId) {
      return prompts.get(sandboxId) ?? null
    },
    async getPlaybookUses(id) {
      const of = [...triggers, ...schedules].filter((t) => t.playbook?.id === id)
      return {
        uses: of.map((t) => ({
          id: t.id,
          name: t.name,
          repoUrl: t.repoUrl,
          schedule: "cron" in t,
          version: t.playbook!.version,
        })),
        others: 0,
      }
    },
    async getSandboxBrief(sandboxId) {
      return structuredClone(briefs.get(sandboxId) ?? null)
    },
    async suggest(shareId, text) {
      if (!text.trim()) {
        throw new ApiError(422, "validation_failed", "escreva a sugestão")
      }
      if (suggestions.filter((s) => s.shareId === shareId && s.state === "pending").length >= 3) {
        throw new ApiError(429, "too_many_suggestions", "há sugestões demais; espere a resposta das que já enviou")
      }
      return toSuggestion(addSuggestion(shareId, "Dev Demonstração", text))
    },
    async listSuggestions(shareId) {
      const mine = suggestions.filter((s) => s.shareId === shareId)
      for (const s of mine) {
        if (s.state === "pending" && now() - Date.parse(s.createdAt) > 15_000) {
          answerSuggestion(s.id, { state: "accepted", delivery: "sent" })
        }
      }
      return mine.map(toSuggestion)
    },
    async withdrawSuggestion(_, id) {
      answerSuggestion(id, { state: "withdrawn" })
    },
    async acceptSuggestion(_, id, { copied }) {
      return toSuggestion(answerSuggestion(id, { state: "accepted", delivery: copied ? "copied" : "sent" }))
    },
    async refuseSuggestion(_, id) {
      answerSuggestion(id, { state: "refused" })
    },
    async openPreview(sandboxId, port) {
      find(sandboxId)
      // Na demonstração não há sandbox: a página em branco faz o papel da aplicação.
      return { url: `about:blank#${sandboxId}-${port}` }
    },
    async uploadAttachment(sandboxId, file) {
      find(sandboxId)
      return { path: `/home/dev/.remote-agents/anexos/${file.name}` }
    },
  }
  return api
}

const demoPatch = (path: string) =>
  [
    `diff --git a/${path} b/${path}`,
    `--- a/${path}`,
    `+++ b/${path}`,
    "@@ -10,4 +10,7 @@ export function login() {",
    "   const session = start()",
    "-  session.timeout = 60",
    "+  // Uma hora: o SSO renova antes de expirar.",
    "+  session.timeout = 3600",
    "+  session.renew = true",
    "   return session",
    " }",
    "",
  ].join("\n")

/** Versão simples da validação do servidor, só para a demonstração. */
function demoHost(raw: string): string {
  let host = raw.trim().toLowerCase()
  host = host
    .replace(/^[a-z]+:\/\//, "")
    .split("/")[0]
    .replace(/:\d+$/, "")
    .replace(/^\*\./, ".")
  if (!host.replace(/^\./, "").includes(".")) {
    throw new ApiError(422, "invalid_input", "Informe um domínio completo, como pypi.org.")
  }
  return host
}

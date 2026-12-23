import {
  ApiError,
  type PlatformApi,
  type SandboxVariable,
  type Setting,
  type TeamVariable,
  type VariableChoice,
  type VariableOrigin,
  type VariableRequest,
} from "./types"

type VariableApi = Pick<
  PlatformApi,
  | "listSecrets"
  | "putSecret"
  | "deleteSecret"
  | "listVariables"
  | "putVariable"
  | "deleteVariable"
  | "listTeamVariables"
  | "putTeamVariable"
  | "deleteTeamVariable"
  | "getSandboxVariables"
  | "freeSandboxVariable"
  | "holdSandboxVariable"
>

interface Deps {
  now: () => number
  /** Se as sandboxes do time recebem as dele, e quem decidiu. */
  enabled: (teamId: string) => Setting<boolean>
  /** Se as tarefas do time podem receber as da pessoa. */
  tasks?: (teamId?: string) => boolean
  sandbox: (id: string) => {
    teamId?: string
    repoUrl?: string
    taskVariables?: { choice: VariableChoice; freed: string[] }
  }
}

const LIMIT = 50
const repoName = (url: string) =>
  url
    .trim()
    .toLowerCase()
    .replace(/^https:\/\//, "")
    .replace(/\.git$/, "")

function checkName(name: string) {
  if (!/^[A-Z_][A-Z0-9_]*$/.test(name)) {
    throw new ApiError(400, "invalid_request", "Use MAIÚSCULAS, números e _.")
  }
}

/** As variáveis da demonstração, com a mesma precedência do servidor (ADR 0039). */
export function demoVariables({ now, enabled, tasks = () => true, sandbox }: Deps): VariableApi {
  let counter = 0
  const everywhere = new Set(["NPM_TOKEN"])
  const at = new Date(now()).toISOString()
  const make = (id: string, name: string, repo: string, savedBy?: string): TeamVariable => ({
    id,
    name,
    repo,
    hasValue: true,
    savedBy,
    createdAt: at,
    updatedAt: at,
  })
  const own = [make("var-1", "DATABASE_URL", "gitlab.com/empresa/api")]
  const ofTeams = new Map([
    [
      "team-pagamentos",
      [
        make("var-2", "NPM_TOKEN", "", "Bia Souza"),
        make("var-3", "SENTRY_DSN", "", "Bia Souza"),
        make("var-4", "SENTRY_DSN", "gitlab.com/empresa/api", "Dev Demonstração"),
      ],
    ],
  ])
  const ofTeam = (id: string) => {
    if (!ofTeams.has(id)) ofTeams.set(id, [])
    return ofTeams.get(id)!
  }
  const put = (list: TeamVariable[], { name, repo = "" }: VariableRequest, savedBy?: string) => {
    checkName(name)
    const where = repoName(repo)
    if (where && where.split("/").length < 3) {
      throw new ApiError(422, "validation_failed", `"${repo}" não é um repositório (ex.: gitlab.example.com/acme/api)`)
    }
    const known = list.find((v) => v.name === name && v.repo === where)
    if (known) return known
    if (list.length >= LIMIT) {
      throw new ApiError(409, "conflict", "O limite de variáveis foi atingido; apague uma que não se usa.")
    }
    counter += 1
    const saved = make(`var-demo${counter}`, name, where, savedBy)
    list.push(saved)
    list.sort((a, b) => a.name.localeCompare(b.name) || a.repo.localeCompare(b.repo))
    return saved
  }
  const remove = (list: TeamVariable[], id: string) => {
    const i = list.findIndex((v) => v.id === id)
    if (i < 0) throw new ApiError(404, "not_found", "não encontrado")
    list.splice(i, 1)
  }
  const taskOf = (id: string) => {
    const { taskVariables } = sandbox(id)
    if (!taskVariables) throw new ApiError(409, "conflict", "Foi você que abriu esta sandbox: ela já recebe todas.")
    return taskVariables
  }
  return {
    async listSecrets() {
      return [...everywhere].sort()
    },
    async putSecret(name) {
      checkName(name)
      everywhere.add(name)
    },
    async deleteSecret(name) {
      everywhere.delete(name)
    },
    async listVariables() {
      return structuredClone({ items: own, limit: LIMIT })
    },
    async putVariable(req) {
      return structuredClone(put(own, req))
    },
    async deleteVariable(id) {
      remove(own, id)
    },
    async listTeamVariables(teamId) {
      return structuredClone({ items: ofTeam(teamId), limit: LIMIT, enabled: enabled(teamId) })
    },
    async putTeamVariable(teamId, req) {
      if (!enabled(teamId).value) {
        throw new ApiError(409, "conflict", "As variáveis de time estão desligadas.")
      }
      return structuredClone(put(ofTeam(teamId), req, "Dev Demonstração"))
    },
    async deleteTeamVariable(teamId, id) {
      remove(ofTeam(teamId), id)
    },
    async getSandboxVariables(id) {
      const { teamId, repoUrl = "", taskVariables: task } = sandbox(id)
      const repo = repoName(repoUrl)
      const team = teamId ? ofTeam(teamId).filter((v) => !v.repo || v.repo === repo) : []
      const off = !!teamId && !enabled(teamId).value
      const found = new Map<string, VariableOrigin[]>()
      const add = (name: string, origin: VariableOrigin) => found.set(name, [...(found.get(name) ?? []), origin])
      const allowed = tasks(teamId)
      const held = new Set<string>()
      const mine = (name: string, origin: VariableOrigin) => {
        const { choice, freed } = task ?? { choice: { mode: "all" }, freed: [] }
        const goes = choice.mode === "all" || choice.names?.includes(name) || freed.includes(name)
        if (!task || (allowed && goes)) add(name, origin)
        else held.add(name)
      }
      own.filter((v) => v.repo === repo).forEach((v) => mine(v.name, { scope: "own_repo", repo }))
      everywhere.forEach((name) => mine(name, { scope: "own" }))
      if (!off) {
        team.filter((v) => v.repo).forEach((v) => add(v.name, { scope: "team_repo", repo }))
        team.filter((v) => !v.repo).forEach((v) => add(v.name, { scope: "team" }))
      }
      const items = [...found]
        .map(([name, [from, ...over]]): SandboxVariable => ({ name, from, over }))
        .sort((a, b) => a.name.localeCompare(b.name))
      return structuredClone({
        items,
        teamOff: off && team.length > 0,
        outdated: false,
        task: task && { mode: task.choice.mode, off: !allowed, freed: task.freed, held: [...held].sort() },
      })
    },
    async freeSandboxVariable(id, name) {
      checkName(name)
      const task = taskOf(id)
      task.freed = [...new Set([...task.freed, name])].sort()
    },
    async holdSandboxVariable(id, name) {
      const task = taskOf(id)
      task.freed = task.freed.filter((n) => n !== name)
    },
  }
}

import { SKILL_FILE, INSTRUCTIONS_FILE, SKILL_EXAMPLE, skillName } from "../profiles"
import { fillPlaybook, missingFields, playbookText } from "../playbooks"
import { DEMO_PLAYBOOKS } from "./demo-playbooks"
import { demoMcpServers } from "./demo-mcp-servers"
import {
  ApiError,
  type ComposedSkill,
  type PlatformApi,
  type Playbook,
  type Profile,
  type ProfileItem,
  type ProfileLayer,
  type ProfileLevel,
  type ProfilePolicy,
  type SandboxProfile,
  type TeamProfilePolicy,
  type UsablePlaybook,
} from "./types"

type ProfileApi = Pick<
  PlatformApi,
  | "getProfile"
  | "saveInstructions"
  | "createSkill"
  | "importSkill"
  | "getProfileItem"
  | "updateSkill"
  | "setSkillState"
  | "deleteProfileItem"
  | "listProfileVersions"
  | "restoreProfileItem"
  | "dismissSkill"
  | "previewProfile"
  | "getProfilePolicy"
  | "setProfilePolicy"
  | "getTeamProfilePolicy"
  | "setTeamProfilePolicy"
  | "getSandboxProfile"
  | "listPlaybooks"
  | "listPlaybookExamples"
  | "createPlaybook"
  | "updatePlaybook"
  | "renderPlaybook"
  | "applySandboxProfile"
  | "listMcpServers"
  | "createMcpServer"
  | "updateMcpServer"
  | "deleteMcpServer"
  | "testMcpServer"
  | "approveMcpIssuer"
  | "connectMcp"
  | "setMcpLoginTasks"
  | "disconnectMcp"
  | "listMcpLogins"
  | "getMcpAuthorization"
>

const LEVELS: ProfileLevel[] = ["organization", "team", "person"]
const NAMES: Record<ProfileLevel, string> = {
  organization: "da organização",
  team: "do time Pagamentos",
  person: "pessoal de Dev Demonstração",
}
const TEAM_ID = "team-pagamentos"

const skillText = (name: string, description: string, body: string) =>
  `---\nname: ${name}\ndescription: ${description}\n---\n\n${body}\n`

/** Os perfis da demonstração, em memória, com a composição do servidor em versão curta. */
export function demoProfiles(now: () => number): ProfileApi & { countPlaybook: (id?: string) => void } {
  let counter = 0
  let policy: ProfilePolicy = {
    personalSkills: true,
    commands: false,
    maxFileKb: 256,
    maxFiles: 50,
    maxSkills: 30,
    maxLevelKb: 1024,
    personalPlaybooks: true,
    maxPlaybooks: 50,
    personalMcp: true,
    mcpLogins: true,
    maxMcpServers: 10,
    maxMcpKb: 1024,
    mcpSeconds: 60,
  }
  const teamPolicies = new Map<string, TeamProfilePolicy>()
  const dismissed = new Set<string>()
  // A versão em vigor é a última de cada lista.
  const items = new Map<string, ProfileItem[]>()
  const applied = new Map<string, { layers: ProfileLayer[]; at: string }>()

  const build = (base: Partial<ProfileItem>, files: Record<string, string>): ProfileItem => {
    const text = Object.values(files).join("\n")
    const size = new Blob([text]).size
    return {
      id: "",
      level: "person",
      kind: "skill",
      name: "",
      enabled: true,
      required: false,
      version: 1,
      authorId: "demo",
      authorName: "Dev Demonstração",
      ...base,
      description: base.playbook
        ? base.playbook.description
        : base.kind === "instructions"
          ? ""
          : (/^description:\s*(.+)$/m.exec(text)?.[1] ?? ""),
      commands: Object.keys(files).some((f) => /\.(sh|py|js)$/.test(f)),
      hash: [...text]
        .reduce((h, c) => (h * 31 + c.charCodeAt(0)) >>> 0, 7)
        .toString(16)
        .padStart(8, "0")
        .repeat(8),
      size,
      savedAt: base.savedAt ?? new Date(now()).toISOString(),
      files,
    }
  }
  const add = (base: Partial<ProfileItem>, files: Record<string, string>) => {
    counter += 1
    const item = build({ id: `prf-demo${counter}`, ...base }, files)
    items.set(item.id, [item])
    return item
  }
  const hoursAgo = (h: number) => new Date(now() - h * 3_600_000).toISOString()
  const bia = { authorId: "bia", authorName: "Bia Campos" }
  add(
    { level: "organization", kind: "instructions", savedAt: hoursAgo(200) },
    {
      [INSTRUCTIONS_FILE]:
        "- Escreva commits, comentários e descrições de MR em português.\n- Nunca registre **dados de clientes** em log.\n- Em dúvida entre duas soluções, prefira a que o repositório já usa.",
    }
  )
  add(
    { level: "organization", name: "abrir-mr", required: true, savedAt: hoursAgo(190) },
    {
      [SKILL_FILE]: skillText(
        "abrir-mr",
        "Prepara e abre um merge request no padrão da Acme. Use ao terminar uma tarefa com mudanças para revisar.",
        "1. Rode os testes e o lint.\n2. Escreva o título em Conventional Commits.\n3. Siga o modelo em [referencias/modelo.md](referencias/modelo.md)."
      ),
      "referencias/modelo.md": "## O que muda\n\n## Como testar\n\n## Riscos\n",
    }
  )
  add(
    { level: "team", teamId: TEAM_ID, name: "revisar-migracao", savedAt: hoursAgo(30), ...bia },
    { [SKILL_FILE]: SKILL_EXAMPLE }
  )
  add(
    { level: "person", name: "abrir-mr", savedAt: hoursAgo(5) },
    {
      [SKILL_FILE]: skillText(
        "abrir-mr",
        "O meu jeito de abrir MRs, com capturas de tela.",
        "Inclua uma captura de tela."
      ),
    }
  )

  // O do time já tem duas versões, para o histórico ter o que mostrar.
  const [defect, dependency] = DEMO_PLAYBOOKS
  const addPlaybook = (base: Partial<ProfileItem>, playbook: Playbook) =>
    add({ kind: "playbook", ...base, name: playbook.name, playbook }, { [playbook.name]: playbookText(playbook) })
  addPlaybook({ id: "prf-defeito", level: "organization", uses: 128, savedAt: hoursAgo(300) }, defect)
  const old = addPlaybook(
    { id: "prf-dependencia", level: "team", teamId: TEAM_ID, uses: 14, savedAt: hoursAgo(90), ...bia },
    dependency
  )
  const newer = { ...dependency, text: `${dependency.text}\n4. Diga no MR o que não deu para testar.` }
  items.set(old.id, [
    old,
    build({ ...old, version: 2, savedAt: hoursAgo(3), playbook: newer }, { [newer.name]: playbookText(newer) }),
  ])

  const current = (id: string) => {
    const list = items.get(id)
    if (!list) throw new ApiError(404, "not_found", "Esse item do perfil não existe.")
    return list[list.length - 1]
  }
  const refOf = (level: string): Pick<ProfileItem, "level" | "teamId"> =>
    level === "me"
      ? { level: "person" }
      : level === "organization"
        ? { level: "organization" }
        : { level: "team", teamId: level }
  const inLevel = (level: string) => {
    const ref = refOf(level)
    return [...items.keys()].map(current).filter((i) => i.level === ref.level && i.teamId === ref.teamId)
  }
  const rules = (teamId = ""): ProfilePolicy => {
    const team = teamPolicies.get(teamId)
    return {
      ...policy,
      personalSkills: policy.personalSkills && (team?.personalSkills ?? true),
      commands: policy.commands && (team?.commands ?? true),
      personalPlaybooks: policy.personalPlaybooks && (team?.personalPlaybooks ?? true),
      personalMcp: policy.personalMcp && (team?.personalMcp ?? true),
      mcpLogins: policy.mcpLogins && (team?.mcpLogins ?? true),
    }
  }
  const replace = (id: string, next: ProfileItem) => {
    items.set(id, [...items.get(id)!, next])
    return next
  }
  const checkSkill = (files: Record<string, string>, level: string, except = "") => {
    const name = skillName(files)
    if (!/^[a-z0-9]+(-[a-z0-9]+)*$/.test(name)) {
      throw new ApiError(422, "validation_failed", "O SKILL.md precisa de name, em minúsculas e com hífens.")
    }
    if (inLevel(level).some((i) => i.kind === "skill" && i.name === name && i.id !== except)) {
      throw new ApiError(409, "conflict", `Já existe a skill ${name} neste perfil.`)
    }
    return name
  }

  const levelOf = (i: ProfileItem) => i.teamId ?? (i.level === "person" ? "me" : i.level)
  const checkPlaybook = (p: Playbook, level: string, except = "") => {
    if (level === "me" && !policy.personalPlaybooks) {
      throw new ApiError(422, "validation_failed", "as regras da organização não aceitam playbooks pessoais")
    }
    if (inLevel(level).some((i) => i.kind === "playbook" && i.name === p.name && i.id !== except)) {
      throw new ApiError(409, "conflict", `Já existe o playbook ${p.name} neste perfil.`)
    }
    if (/\b(ghp_|glpat-|sk-)[\w-]{16,}/.test(JSON.stringify(p))) {
      throw new ApiError(
        422,
        "validation_failed",
        "o playbook parece conter uma credencial; guarde-a em Variáveis de ambiente e cite só o nome"
      )
    }
  }
  const usable = (i: ProfileItem, playbook: Playbook): UsablePlaybook => {
    const found = { ...i, playbook, files: undefined }
    return structuredClone(found)
  }

  const compose = (teamId: string) => {
    const levels = ["organization", ...(teamId ? [teamId] : []), "me"].flatMap(inLevel)
    const allowed = rules(teamId)
    const winner = new Map<string, string>()
    const skills = levels
      .filter((i) => i.kind === "skill")
      .map((item): ComposedSkill => {
        const skill = { ...item, files: undefined }
        const personal = item.level === "person"
        if (!item.enabled) return { ...skill, state: "disabled" }
        if ((item.commands && !allowed.commands) || (personal && !allowed.personalSkills))
          return { ...skill, state: "blocked" }
        if (!personal && !item.required && dismissed.has(item.id)) return { ...skill, state: "dismissed" }
        const hiddenBy = winner.get(item.name)
        if (hiddenBy) return { ...skill, state: "hidden", hiddenBy }
        winner.set(item.name, item.id)
        return { ...skill, state: "active" }
      })
    return { instructions: levels.filter((i) => i.kind === "instructions"), skills }
  }
  const layersOf = (teamId: string): ProfileLayer[] => {
    const { instructions, skills } = compose(teamId)
    return [...instructions, ...skills.filter((s) => s.state === "active")].map((i) => ({
      level: i.level,
      kind: i.kind,
      itemId: i.id,
      name: i.name,
      version: i.version,
      hash: i.hash,
    }))
  }
  // A sandbox da demonstração recebeu o perfil antes da última skill do time.
  applied.set("sbx-api", {
    layers: layersOf(TEAM_ID).filter((l) => l.level === "organization"),
    at: hoursAgo(48),
  })
  const status = (sandboxId: string): SandboxProfile => {
    const known = applied.get(sandboxId)
    const layers = known?.layers ?? []
    return {
      applied: !!known,
      appliedAt: known?.at,
      hash: known ? "demo" : "",
      layers,
      outdated: !!known && JSON.stringify(layers) !== JSON.stringify(layersOf(TEAM_ID)),
      noMcp: false,
      error: "",
    }
  }

  const servers = demoMcpServers(now, async () => policy)
  return {
    ...servers,
    async getProfile(level): Promise<Profile> {
      const list = inLevel(level)
      const ref = refOf(level)
      return {
        ...ref,
        canEdit: true,
        instructions: list.find((i) => i.kind === "instructions") ?? null,
        skills: list
          .filter((i) => i.kind === "skill")
          .map((i) => ({ ...i, files: undefined }))
          .sort((a, b) => a.name.localeCompare(b.name)),
        playbooks: list
          .filter((i) => i.kind === "playbook")
          .map((i) => ({ ...i, files: undefined, playbook: undefined }))
          .sort((a, b) => a.name.localeCompare(b.name)),
        dismissed: list.filter((i) => dismissed.has(i.id)).map((i) => i.id),
        policy: rules(ref.teamId),
        size: list.filter((i) => i.kind !== "playbook").reduce((sum, i) => sum + i.size, 0),
      }
    },
    async saveInstructions(level, text, version) {
      const old = inLevel(level).find((i) => i.kind === "instructions")
      if (version !== (old?.version ?? 0))
        throw new ApiError(409, "conflict", "Alguém salvou outra versão enquanto isso.")
      const files = { [INSTRUCTIONS_FILE]: text }
      if (old && !text.trim()) items.delete(old.id)
      else if (old)
        replace(old.id, build({ id: old.id, ...refOf(level), kind: "instructions", version: version + 1 }, files))
      else if (text.trim()) add({ ...refOf(level), kind: "instructions" }, files)
    },
    async createSkill(level, files) {
      return add({ ...refOf(level), name: checkSkill(files, level) }, files)
    },
    async importSkill(_level, file) {
      const name = file.name.replace(/\.(zip|tar\.gz|tgz)$/, "")
      return { [SKILL_FILE]: skillText(name, "Importada de um arquivo. Diga aqui quando usar.", "1. Primeiro passo.") }
    },
    async getProfileItem(id, version) {
      const found = version ? items.get(id)?.find((i) => i.version === version) : current(id)
      if (!found) throw new ApiError(404, "not_found", "Essa versão não existe.")
      return structuredClone(found)
    },
    async listPlaybooks() {
      return ["me", TEAM_ID, "organization"]
        .flatMap(inLevel)
        .flatMap((i) =>
          i.playbook && (i.level !== "person" || policy.personalPlaybooks) ? [usable(i, i.playbook)] : []
        )
    },
    async listPlaybookExamples() {
      return structuredClone(DEMO_PLAYBOOKS)
    },
    async createPlaybook(level, playbook) {
      checkPlaybook(playbook, level)
      return addPlaybook({ ...refOf(level), uses: 0 }, playbook)
    },
    async updatePlaybook(id, playbook, version) {
      const old = current(id)
      if (old.version !== version) throw new ApiError(409, "conflict", "Alguém salvou outra versão enquanto isso.")
      checkPlaybook(playbook, levelOf(old), id)
      const { level, teamId, kind, uses } = old
      return replace(
        id,
        build(
          { id, level, teamId, kind, uses, name: playbook.name, version: version + 1, playbook },
          { [playbook.name]: playbookText(playbook) }
        )
      )
    },
    async renderPlaybook(id, { version, values }) {
      const found = items.get(id)?.find((i) => i.version === version)?.playbook
      if (!found) throw new ApiError(404, "not_found", "Esse playbook não existe.")
      const [missing] = missingFields(found, values)
      if (missing) throw new ApiError(422, "validation_failed", `preencha o campo "${missing.label}"`)
      return fillPlaybook(found, values)
    },
    countPlaybook(id) {
      const list = id && items.get(id)
      if (list) items.set(id, [...list.slice(0, -1), { ...current(id), uses: (current(id).uses ?? 0) + 1 }])
    },
    async updateSkill(id, files, version) {
      const old = current(id)
      if (old.version !== version) throw new ApiError(409, "conflict", "Alguém salvou outra versão enquanto isso.")
      const name = checkSkill(files, old.teamId ?? (old.level === "person" ? "me" : old.level), id)
      const { level, teamId, enabled, required } = old
      return replace(id, build({ id, level, teamId, enabled, required, name, version: version + 1 }, files))
    },
    async setSkillState(id, state) {
      const next = { ...current(id), ...state }
      items.set(id, [...items.get(id)!.slice(0, -1), next])
      return next
    },
    async deleteProfileItem(id) {
      items.delete(id)
    },
    async listProfileVersions(id) {
      current(id)
      return [...items.get(id)!].reverse()
    },
    async restoreProfileItem(id, version) {
      const [old, now_] = [items.get(id)?.find((i) => i.version === version), current(id)]
      if (!old) throw new ApiError(404, "not_found", "Essa versão não existe.")
      const { level, teamId, kind, enabled, required, uses } = now_
      return replace(
        id,
        build(
          {
            id,
            level,
            teamId,
            kind,
            enabled,
            required,
            uses,
            name: old.name,
            version: now_.version + 1,
            playbook: old.playbook,
          },
          old.files!
        )
      )
    },
    async dismissSkill(id, on) {
      if (on && current(id).required) throw new ApiError(409, "conflict", "Essa skill é obrigatória.")
      if (on) dismissed.add(id)
      else dismissed.delete(id)
    },
    async previewProfile(teamId) {
      const { instructions, skills } = compose(teamId)
      const active = skills.filter((s) => s.state === "active")
      const parts = instructions.map((i) => `### Perfil ${NAMES[i.level]}\n\n${i.files![INSTRUCTIONS_FILE]}`)
      const names = LEVELS.flatMap((level) => {
        const own = active.filter((s) => s.level === level).map((s) => s.name)
        return own.length > 0 ? [`- Perfil ${NAMES[level]}: ${own.join(", ")}`] : []
      })
      if (names.length > 0) parts.push(`### Skills dos perfis\n\n${names.join("\n")}`)
      const intro = "## Perfis\n\nSe duas partes se contradisserem, siga a que vem antes."
      const base = "# Remote Agents\n\nVocê está numa sandbox da plataforma."
      const lists = await Promise.all(
        ["organization", ...(teamId ? [teamId] : []), "me"].map((l) => servers.listMcpServers(l))
      )
      const mcpServers = lists
        .flatMap((l) => (l.allowed ? l.items.filter((s) => s.enabled && s.blocked !== "issuer" && s.blocked !== "logins") : []))
        .filter((s, i, all) => all.findIndex((o) => o.name === s.name) === i)
        .map(({ id, level, name, description, blocked }) => ({ id, level, name, description, blocked }))
      return {
        instructions,
        skills,
        mcpServers,
        context: [base, ...(parts.length > 0 ? [intro, ...parts] : [])].join("\n\n"),
      }
    },
    async getProfilePolicy() {
      return { ...policy }
    },
    async setProfilePolicy(next) {
      policy = { ...next }
    },
    async getTeamProfilePolicy(teamId) {
      return {
        personalSkills: true,
        commands: true,
        personalPlaybooks: true,
        personalMcp: true,
        mcpLogins: true,
        ...teamPolicies.get(teamId),
      }
    },
    async setTeamProfilePolicy(teamId, next) {
      teamPolicies.set(teamId, { ...next })
    },
    async getSandboxProfile(sandboxId) {
      return status(sandboxId)
    },
    async applySandboxProfile(sandboxId) {
      applied.set(sandboxId, { layers: layersOf(TEAM_ID), at: new Date(now()).toISOString() })
      return status(sandboxId)
    },
  }
}

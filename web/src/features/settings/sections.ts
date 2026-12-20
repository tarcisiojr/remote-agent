export type SettingsSectionId = "gitlab" | "github" | "secrets" | "blueprints" | "automation" | "memory" | "theme" | "audit"

export interface SettingsGroup {
  label: string
  items: { id: SettingsSectionId; label: string }[]
}

const PERSONAL: SettingsGroup = {
  label: "Sua conta",
  items: [
    { id: "gitlab", label: "GitLab" },
    { id: "github", label: "GitHub" },
    { id: "secrets", label: "Variáveis de ambiente" },
  ],
}
const AGENTS: SettingsGroup = {
  label: "Agentes",
  items: [
    { id: "blueprints", label: "Blueprints" },
    { id: "automation", label: "Automação" },
    { id: "memory", label: "Memória" },
  ],
}
const COMPANY: SettingsGroup = {
  label: "Empresa",
  items: [
    { id: "theme", label: "Tema" },
    { id: "audit", label: "Auditoria" },
  ],
}

/** Seções visíveis, agrupadas por quem é afetado pela mudança. */
export function settingsGroups(isAdmin: boolean): SettingsGroup[] {
  return isAdmin ? [PERSONAL, AGENTS, COMPANY] : [PERSONAL, AGENTS]
}

/** Devolve a seção pedida, ou a primeira se o usuário não tiver acesso a ela. */
export function visibleSection(groups: SettingsGroup[], wanted: SettingsSectionId): SettingsSectionId {
  const ids = groups.flatMap((g) => g.items.map((i) => i.id))
  return ids.includes(wanted) ? wanted : ids[0]
}

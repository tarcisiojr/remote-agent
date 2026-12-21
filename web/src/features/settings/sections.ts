export type SettingsSectionId =
  | "password"
  | "gitlab"
  | "github"
  | "secrets"
  | "notifications"
  | "blueprints"
  | "automation"
  | "memory"
  | "access"
  | "agents"
  | "limits"
  | "network"
  | "theme"
  | "audit"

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
    { id: "notifications", label: "Avisos" },
  ],
}
const PASSWORD: SettingsGroup["items"][number] = { id: "password", label: "Senha" }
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
    { id: "access", label: "Acesso" },
    { id: "agents", label: "Agentes homologados" },
    { id: "limits", label: "Tempos e limites" },
    { id: "network", label: "Rede" },
    { id: "theme", label: "Tema" },
    { id: "audit", label: "Auditoria" },
  ],
}

/** Seções visíveis, agrupadas por quem é afetado pela mudança. A senha só existe nas contas da plataforma. */
export function settingsGroups(isAdmin: boolean, isLocal = false): SettingsGroup[] {
  const personal = isLocal ? { ...PERSONAL, items: [...PERSONAL.items, PASSWORD] } : PERSONAL
  return isAdmin ? [personal, AGENTS, COMPANY] : [personal, AGENTS]
}

/** Devolve a seção pedida, ou a primeira se o usuário não tiver acesso a ela. */
export function visibleSection(groups: SettingsGroup[], wanted: SettingsSectionId): SettingsSectionId {
  const ids = groups.flatMap((g) => g.items.map((i) => i.id))
  return ids.includes(wanted) ? wanted : ids[0]
}

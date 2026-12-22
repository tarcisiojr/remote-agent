import type { Me } from "@/lib/api"
import { allows } from "@/lib/permissions"

export type SettingsSectionId =
  | "password"
  | "connections"
  | "secrets"
  | "notifications"
  | "tokens"
  | "blueprints"
  | "automation"
  | "webhooks"
  | "memory"
  | "profiles"
  | "access"
  | "teams"
  | "security"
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
    { id: "connections", label: "Contas de código" },
    { id: "secrets", label: "Variáveis de ambiente" },
    { id: "notifications", label: "Avisos" },
    { id: "tokens", label: "Tokens de API" },
  ],
}
const PASSWORD: SettingsGroup["items"][number] = { id: "password", label: "Senha" }
type GuardedItem = SettingsGroup["items"][number] & { action: string }

/** Cada seção aparece para quem pode a ação dela. */
const AGENTS: GuardedItem[] = [
  { id: "blueprints", label: "Blueprints", action: "agents:use" },
  { id: "profiles", label: "Perfis e skills", action: "organization:profile" },
  { id: "automation", label: "Automação", action: "agents:use" },
  { id: "webhooks", label: "Webhooks", action: "agents:use" },
  { id: "memory", label: "Memória", action: "agents:use" },
]
const COMPANY: GuardedItem[] = [
  { id: "access", label: "Acesso", action: "access:manage" },
  { id: "teams", label: "Times", action: "teams:create" },
  { id: "security", label: "Segurança", action: "organization:manage" },
  { id: "agents", label: "Agentes homologados", action: "agents:manage" },
  { id: "limits", label: "Tempos e limites", action: "limits:manage" },
  { id: "network", label: "Rede", action: "network:manage" },
  { id: "theme", label: "Tema", action: "themes:manage" },
  { id: "audit", label: "Auditoria", action: "audit:read" },
]

/** Seções visíveis, agrupadas por quem é afetado pela mudança. A senha só existe nas contas da plataforma. */
export function settingsGroups(me: Pick<Me, "can" | "teams" | "local">): SettingsGroup[] {
  const personal = me.local ? { ...PERSONAL, items: [...PERSONAL.items, PASSWORD] } : PERSONAL
  const agents = AGENTS.filter((s) => allows(me, s.action))
  const inTeam = me.teams.some((t) => allows(t, "team:view"))
  const company = COMPANY.filter((s) => allows(me, s.action) || (inTeam && (s.id === "teams" || s.id === "security")))
  return [personal, ...group("Agentes", agents), ...group("Empresa", company)]
}

const group = (label: string, items: GuardedItem[]): SettingsGroup[] =>
  items.length > 0 ? [{ label, items: items.map(({ id, label }) => ({ id, label })) }] : []

/** Devolve a seção pedida, ou a primeira se o usuário não tiver acesso a ela. */
export function visibleSection(groups: SettingsGroup[], wanted: SettingsSectionId): SettingsSectionId {
  const ids = groups.flatMap((g) => g.items.map((i) => i.id))
  return ids.includes(wanted) ? wanted : ids[0]
}

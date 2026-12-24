import type { Me } from "@/lib/api"
import { allows } from "@/lib/permissions"

export type SettingsSectionId =
  | "password"
  | "logins"
  | "agent-logins"
  | "recordings"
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
  | "chat"
  | "agents"
  | "limits"
  | "network"
  | "theme"
  | "audit"
  | "retention"
  | "usage"

export interface SettingsGroup {
  label: string
  items: { id: SettingsSectionId; label: string }[]
}

type GuardedItem = SettingsGroup["items"][number] & { action?: string }

const PERSONAL: { label: string; items: GuardedItem[] } = {
  label: "Sua conta",
  items: [
    { id: "connections", label: "Contas de código" },
    { id: "secrets", label: "Variáveis de ambiente" },
    { id: "agent-logins", label: "Login dos agentes", action: "agents:use" },
    { id: "recordings", label: "Gravações" },
    { id: "notifications", label: "Avisos" },
    { id: "tokens", label: "Tokens de API" },
    { id: "logins", label: "Logins" },
  ],
}
const USAGE: SettingsGroup["items"][number] = { id: "usage", label: "Uso" }
const PASSWORD: SettingsGroup["items"][number] = { id: "password", label: "Senha e segundo fator" }

/** Cada seção aparece para quem pode a ação dela; sem ação, para todos. */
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
  { id: "security", label: "Segurança" },
  { id: "chat", label: "Chat", action: "chat:manage" },
  { id: "agents", label: "Agentes homologados", action: "agents:manage" },
  { id: "limits", label: "Tempos e limites", action: "limits:manage" },
  { id: "network", label: "Rede", action: "network:manage" },
  { id: "theme", label: "Tema", action: "themes:manage" },
  { id: "audit", label: "Auditoria", action: "audit:read" },
  { id: "retention", label: "Retenção de dados", action: "retention:manage" },
  { ...USAGE, action: "usage:read" },
]

/** Seções visíveis, agrupadas por quem é afetado pela mudança. A senha só existe nas contas da plataforma. */
export function settingsGroups(me: Pick<Me, "can" | "teams" | "local">): SettingsGroup[] {
  // Quem vê o uso da organização acha o próprio na mesma tela.
  const own = allows(me, "usage:read") ? [] : [USAGE]
  const open = (s: GuardedItem) => !s.action || allows(me, s.action)
  const personal = [...PERSONAL.items.filter(open), ...own, ...(me.local ? [PASSWORD] : [])]
  const agents = AGENTS.filter(open)
  const inTeam = me.teams.some((t) => allows(t, "team:view"))
  const company = COMPANY.filter((s) => open(s) || (inTeam && s.id === "teams"))
  return [...group(PERSONAL.label, personal), ...group("Agentes", agents), ...group("Empresa", company)]
}

const group = (label: string, items: GuardedItem[]): SettingsGroup[] =>
  items.length > 0 ? [{ label, items: items.map(({ id, label }) => ({ id, label })) }] : []

/** Devolve a seção pedida, ou a primeira se o usuário não tiver acesso a ela. */
export function visibleSection(groups: SettingsGroup[], wanted: SettingsSectionId): SettingsSectionId {
  const ids = groups.flatMap((g) => g.items.map((i) => i.id))
  return ids.includes(wanted) ? wanted : ids[0]
}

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
  | "access"
  | "teams"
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
const AGENTS: SettingsGroup = {
  label: "Agentes",
  items: [
    { id: "blueprints", label: "Blueprints" },
    { id: "automation", label: "Automação" },
    { id: "webhooks", label: "Webhooks" },
    { id: "memory", label: "Memória" },
  ],
}
/** Da organização: cada seção aparece para quem pode a ação dela. */
const COMPANY: (SettingsGroup["items"][number] & { action: string })[] = [
  { id: "access", label: "Acesso", action: "access:manage" },
  { id: "teams", label: "Times", action: "teams:create" },
  { id: "agents", label: "Agentes homologados", action: "agents:manage" },
  { id: "limits", label: "Tempos e limites", action: "limits:manage" },
  { id: "network", label: "Rede", action: "network:manage" },
  { id: "theme", label: "Tema", action: "themes:manage" },
  { id: "audit", label: "Auditoria", action: "audit:read" },
]

/** Seções visíveis, agrupadas por quem é afetado pela mudança. A senha só existe nas contas da plataforma. */
export function settingsGroups(me: Pick<Me, "can" | "teams" | "local">): SettingsGroup[] {
  const personal = me.local ? { ...PERSONAL, items: [...PERSONAL.items, PASSWORD] } : PERSONAL
  const company = COMPANY.filter(
    (s) => allows(me, s.action) || (s.id === "teams" && me.teams.some((t) => allows(t, "team:view")))
  )
  return [
    personal,
    ...(allows(me, "agents:use") ? [AGENTS] : []),
    ...(company.length > 0 ? [{ label: "Empresa", items: company.map(({ id, label }) => ({ id, label })) }] : []),
  ]
}

/** Devolve a seção pedida, ou a primeira se o usuário não tiver acesso a ela. */
export function visibleSection(groups: SettingsGroup[], wanted: SettingsSectionId): SettingsSectionId {
  const ids = groups.flatMap((g) => g.items.map((i) => i.id))
  return ids.includes(wanted) ? wanted : ids[0]
}

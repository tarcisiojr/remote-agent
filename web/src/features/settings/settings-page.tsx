import { Button } from "@/components/ui/button"
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectLabel,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select"
import { useMe } from "@/features/auth/auth-gate"
import { RecordingsSection } from "@/features/recordings/recordings-section"
import { cn } from "@/lib/utils"
import { AccessSection } from "./access-section"
import { AgentLoginsSection } from "./agent-logins-section"
import { AgentsSection } from "./agents-section"
import { ApiTokensSection } from "./api-tokens-section"
import { AuditSection } from "./audit-section"
import { RetentionSection } from "./retention-section"
import { AutomationSection } from "./automation/automation-section"
import { BlueprintsSection } from "./blueprints-section"
import { ChatSection } from "./chat-section"
import { ConnectionsSection } from "./connections/connections-section"
import { LimitsSection } from "./limits-section"
import { LoginsSection } from "./logins-section"
import { MemorySection } from "./memory-section"
import { NetworkSection } from "./network/network-section"
import { PasswordSection } from "./password-section"
import { ProfilesSection } from "./profiles/profiles-section"
import { SectionIcon } from "./section-icon"
import { NotificationsSection } from "./notifications-section"
import { SecretsSection } from "./secrets-section"
import { SecuritySection } from "./security/security-section"
import { settingsGroups, visibleSection, type SettingsGroup, type SettingsSectionId } from "./sections"
import { TeamsSection } from "./teams-section"
import { ThemesSection } from "./themes-section"
import { UsageSection } from "./usage/usage-section"
import { WebhooksSection } from "./webhooks/webhooks-section"

interface SettingsPageProps {
  section: SettingsSectionId
  /** Nome pedido pelo agente, que abre o formulário de variáveis preenchido. */
  secretName?: string
  onSectionChange: (section: SettingsSectionId) => void
  onOpenSession: (sandboxId: string, session: string) => void
  onShowSandbox: (sandboxId: string) => void
}

/** Configurações, um assunto por vez: menu ao lado no desktop, seletor no tablet. */
export function SettingsPage({
  section,
  secretName,
  onSectionChange,
  onOpenSession,
  onShowSandbox,
}: SettingsPageProps) {
  const me = useMe()
  const groups = settingsGroups(me)
  const current = visibleSection(groups, section)
  return (
    <div className="flex min-h-0 flex-1 flex-col lg:flex-row">
      <SectionNav groups={groups} current={current} onChange={onSectionChange} />
      <SectionSelect groups={groups} current={current} onChange={onSectionChange} />
      {/* A chave recomeça a rolagem do topo a cada troca de assunto. */}
      <div key={current} className="min-h-0 min-w-0 flex-1 overflow-auto">
        {current === "connections" && (
          <ConnectionsSection onShowSandbox={onShowSandbox} onOpenAutomation={() => onSectionChange("automation")} />
        )}
        {current === "secrets" && <SecretsSection key={secretName} initialName={secretName} />}
        {current === "recordings" && <RecordingsSection />}
        {current === "notifications" && <NotificationsSection />}
        {current === "tokens" && <ApiTokensSection />}
        {current === "agent-logins" && <AgentLoginsSection />}
        {current === "logins" && <LoginsSection />}
        {current === "blueprints" && <BlueprintsSection />}
        {current === "automation" && (
          <AutomationSection onOpenSession={onOpenSession} onOpenConnections={() => onSectionChange("connections")} />
        )}
        {current === "webhooks" && <WebhooksSection />}
        {current === "memory" && <MemorySection />}
        {current === "profiles" && <ProfilesSection />}
        {current === "password" && <PasswordSection />}
        {current === "access" && <AccessSection />}
        {current === "teams" && (
          <TeamsSection onShowSandbox={onShowSandbox} onOpenAutomation={() => onSectionChange("automation")} />
        )}
        {current === "security" && <SecuritySection onOpen={onSectionChange} />}
        {current === "chat" && <ChatSection onOpen={onSectionChange} />}
        {current === "agents" && <AgentsSection />}
        {current === "limits" && <LimitsSection />}
        {current === "network" && <NetworkSection />}
        {current === "theme" && <ThemesSection />}
        {current === "audit" && <AuditSection />}
        {current === "retention" && (
          <RetentionSection
            onOpenLimits={() => onSectionChange("limits")}
            onOpenSecurity={() => onSectionChange("security")}
          />
        )}
        {current === "usage" && <UsageSection />}
      </div>
    </div>
  )
}

interface SectionPickerProps {
  groups: SettingsGroup[]
  current: SettingsSectionId
  onChange: (section: SettingsSectionId) => void
}

function SectionNav({ groups, current, onChange }: SectionPickerProps) {
  return (
    <nav
      aria-label="Seções das configurações"
      className="hidden w-52 shrink-0 flex-col gap-5 overflow-auto border-r border-border px-3 py-5 lg:flex"
    >
      {groups.map((g) => (
        <div key={g.label} className="flex flex-col gap-0.5">
          <h2 className="px-2 pb-1 text-xs font-medium text-muted-foreground">{g.label}</h2>
          {g.items.map((i) => (
            <Button
              key={i.id}
              variant="ghost"
              size="sm"
              aria-current={i.id === current ? "page" : undefined}
              className={cn(
                "h-8 justify-start gap-2.5 px-2 font-normal pointer-coarse:h-11",
                i.id === current &&
                  "bg-sidebar-accent font-medium text-sidebar-accent-foreground hover:bg-sidebar-accent"
              )}
              onClick={() => onChange(i.id)}
            >
              <SectionIcon
                section={i.id}
                className={cn("size-4", i.id === current ? "text-primary" : "text-muted-foreground")}
              />
              {i.label}
            </Button>
          ))}
        </div>
      ))}
    </nav>
  )
}

function SectionSelect({ groups, current, onChange }: SectionPickerProps) {
  const items = groups.flatMap((g) => g.items.map((i) => ({ value: i.id, label: i.label })))
  return (
    <div className="shrink-0 border-b border-border px-6 py-3 lg:hidden">
      <Select items={items} value={current} onValueChange={(v) => v && onChange(v as SettingsSectionId)}>
        <SelectTrigger aria-label="Seção das configurações" className="w-full max-w-xs pointer-coarse:h-11">
          <SelectValue />
        </SelectTrigger>
        <SelectContent>
          {groups.map((g) => (
            <SelectGroup key={g.label}>
              <SelectLabel>{g.label}</SelectLabel>
              {g.items.map((i) => (
                <SelectItem key={i.id} value={i.id}>
                  <SectionIcon section={i.id} className="size-4 text-muted-foreground" />
                  {i.label}
                </SelectItem>
              ))}
            </SelectGroup>
          ))}
        </SelectContent>
      </Select>
    </div>
  )
}

import {
  BellIcon,
  BotIcon,
  BoxesIcon,
  GlobeLockIcon,
  KeyRoundIcon,
  LockKeyholeIcon,
  NotebookTextIcon,
  PaletteIcon,
  ScrollTextIcon,
  TimerIcon,
  UserRoundCogIcon,
  UsersRoundIcon,
  WebhookIcon,
} from "lucide-react"
import type { ComponentType } from "react"

import { GitHubIcon, GitLabIcon } from "@/components/brand-icons"
import type { SettingsSectionId } from "./sections"

const ICONS: Record<SettingsSectionId, ComponentType<{ className?: string }>> = {
  password: LockKeyholeIcon,
  access: UserRoundCogIcon,
  teams: UsersRoundIcon,
  agents: BotIcon,
  gitlab: GitLabIcon,
  github: GitHubIcon,
  secrets: KeyRoundIcon,
  notifications: BellIcon,
  blueprints: BoxesIcon,
  automation: WebhookIcon,
  memory: NotebookTextIcon,
  limits: TimerIcon,
  network: GlobeLockIcon,
  theme: PaletteIcon,
  audit: ScrollTextIcon,
}

/** Ícone de uma seção, o mesmo no menu, no seletor e no título. */
export function SectionIcon({ section, className }: { section: SettingsSectionId; className?: string }) {
  const Icon = ICONS[section]
  return <Icon aria-hidden="true" className={className} />
}

import {
  BellIcon,
  BotIcon,
  BoxesIcon,
  BookMarkedIcon,
  BracesIcon,
  FolderGit2Icon,
  GlobeLockIcon,
  KeyRoundIcon,
  LockKeyholeIcon,
  NotebookTextIcon,
  PaletteIcon,
  ScrollTextIcon,
  SendIcon,
  ShieldIcon,
  TimerIcon,
  UserRoundCogIcon,
  UsersRoundIcon,
  WebhookIcon,
} from "lucide-react"
import type { ComponentType } from "react"

import type { SettingsSectionId } from "./sections"

const ICONS: Record<SettingsSectionId, ComponentType<{ className?: string }>> = {
  password: LockKeyholeIcon,
  access: UserRoundCogIcon,
  teams: UsersRoundIcon,
  security: ShieldIcon,
  agents: BotIcon,
  connections: FolderGit2Icon,
  secrets: KeyRoundIcon,
  notifications: BellIcon,
  tokens: BracesIcon,
  blueprints: BoxesIcon,
  automation: WebhookIcon,
  webhooks: SendIcon,
  memory: NotebookTextIcon,
  profiles: BookMarkedIcon,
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

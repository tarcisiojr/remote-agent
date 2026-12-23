import type { TeamRole } from "@/lib/api"

export const TEAM_ROLES: { value: TeamRole; label: string }[] = [
  { value: "member", label: "Membro" },
  { value: "maintainer", label: "Maintainer" },
]

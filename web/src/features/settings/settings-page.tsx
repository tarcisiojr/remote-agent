import { useMe } from "@/features/auth/auth-gate"
import { AuditSection } from "./audit-section"
import { AutomationSection } from "./automation-section"
import { BlueprintsSection } from "./blueprints-section"
import { GitLabSection } from "./gitlab-section"
import { SecretsSection } from "./secrets-section"
import { ThemesSection } from "./themes-section"

/** Configurações do usuário e, para administradores, as da plataforma. */
export function SettingsPage({ onOpenSession }: { onOpenSession: (sandboxId: string, session: string) => void }) {
  const isAdmin = useMe().role === "admin"
  return (
    <div className="flex flex-col">
      <GitLabSection />
      <SecretsSection />
      <BlueprintsSection />
      <AutomationSection onOpenSession={onOpenSession} />
      {isAdmin && (
        <>
          <ThemesSection />
          <AuditSection />
        </>
      )}
    </div>
  )
}

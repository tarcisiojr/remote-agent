import { AutomationSection } from "./automation-section"
import { GitLabSection } from "./gitlab-section"
import { SecretsSection } from "./secrets-section"

/** Configurações do usuário: conexões, variáveis e automação. */
export function SettingsPage({ onOpenSession }: { onOpenSession: (sandboxId: string, session: string) => void }) {
  return (
    <div className="flex flex-col">
      <GitLabSection />
      <SecretsSection />
      <AutomationSection onOpenSession={onOpenSession} />
    </div>
  )
}

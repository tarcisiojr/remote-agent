import { UnplugIcon } from "lucide-react"

import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert"
import { Button } from "@/components/ui/button"
import { SCM, type ScmProvider } from "@/lib/scm"
import { SchedulesBlock } from "../schedules-block"
import { SettingsSection } from "../settings-section"
import { Triggers } from "./trigger-list"
import { TaskList } from "./task-list"
import { useScmAccounts } from "./use-scm-accounts"

/**
 * Agentes autônomos: uma issue com a label do gatilho, ou o evento de uma
 * ferramenta, abre uma sandbox; comentários na issue ou no MR continuam o trabalho.
 */
export function AutomationSection({
  onOpenSession,
  onOpenScm,
}: {
  onOpenSession: (sandboxId: string, session: string) => void
  onOpenScm: (provider: ScmProvider) => void
}) {
  const accounts = useScmAccounts()
  return (
    <SettingsSection
      id="automation"
      title="Automação"
      description={
        <>
          Uma issue com a label do gatilho, ou um alerta do Grafana, do Datadog e de outras ferramentas, abre uma
          sandbox, e o agente trabalha sozinho. Para falar com ele, comente na issue ou no MR que ele abrir: mesmo que a
          sessão tenha terminado, o trabalho continua. Para o que se repete, agende uma tarefa.
        </>
      }
    >
      {accounts.gitlab === false && accounts.github === false && (
        <Alert>
          <UnplugIcon />
          <AlertTitle>Conecte o GitLab ou o GitHub primeiro</AlertTitle>
          <AlertDescription className="flex flex-col items-start gap-2 [&_p]:mb-0">
            <p>Sem a sua conta, o agente não consegue enviar o branch nem abrir o MR ou PR.</p>
            <div className="flex flex-wrap gap-2">
              {(["gitlab", "github"] as const).map((provider) => (
                <Button
                  key={provider}
                  variant="outline"
                  size="sm"
                  className="pointer-coarse:h-11"
                  onClick={() => onOpenScm(provider)}
                >
                  Conectar {SCM[provider].name}
                </Button>
              ))}
            </div>
          </AlertDescription>
        </Alert>
      )}
      <Triggers />
      <SchedulesBlock />
      <TaskList onOpenSession={onOpenSession} />
    </SettingsSection>
  )
}

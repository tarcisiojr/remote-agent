import { UnplugIcon } from "lucide-react"

import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert"
import { Button } from "@/components/ui/button"
import { useConnections, useMyTeamAccounts } from "@/features/connections/use-connections"
import { SchedulesBlock } from "../schedules-block"
import { SettingsSection } from "../settings-section"
import { QueueList } from "./queue-list"
import { Triggers } from "./trigger-list"
import { TaskList } from "./task-list"

/**
 * Agentes autônomos: uma issue com a label do gatilho, ou o evento de uma
 * ferramenta, abre uma sandbox; comentários na issue ou no MR continuam o trabalho.
 */
export function AutomationSection({
  onOpenSession,
  onOpenConnections,
}: {
  onOpenSession: (sandboxId: string, session: string) => void
  onOpenConnections: () => void
}) {
  const none = useConnections().data?.length === 0
  // Com a conta do time, dá para trabalhar sem uma pessoal.
  const ofTeams = useMyTeamAccounts(none)
  return (
    <SettingsSection
      id="automation"
      title="Automação"
      description={
        <>
          Uma issue com a label do gatilho, ou o alerta de uma ferramenta, abre uma sandbox e o agente trabalha sozinho.
          Para falar com ele, comente na issue ou no MR.
        </>
      }
    >
      {none && ofTeams.length === 0 && (
        <Alert>
          <UnplugIcon />
          <AlertTitle>Conecte uma conta de código primeiro</AlertTitle>
          <AlertDescription className="flex flex-col items-start gap-2 [&_p]:mb-0">
            <p>Sem uma conta do GitLab ou do GitHub, o agente não consegue enviar o branch nem abrir o MR ou PR.</p>
            <Button variant="outline" size="sm" className="pointer-coarse:h-11" onClick={onOpenConnections}>
              Conectar conta
            </Button>
          </AlertDescription>
        </Alert>
      )}
      <Triggers />
      <SchedulesBlock />
      <QueueList />
      <TaskList onOpenSession={onOpenSession} />
    </SettingsSection>
  )
}

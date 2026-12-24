import type { ReactNode } from "react"
import { BellIcon, UnplugIcon } from "lucide-react"

import { Button } from "@/components/ui/button"
import { Field, FieldContent, FieldDescription, FieldLabel } from "@/components/ui/field"
import { Popover, PopoverContent, PopoverHeader, PopoverTitle, PopoverTrigger } from "@/components/ui/popover"
import { Switch } from "@/components/ui/switch"
import { usePanel, type PanelProps } from "@/features/header/use-panel"
import { WaitingBadge, waitingLabel, waitingTotal, type Waiting } from "@/features/header/waiting-badge"
import { alertedSessions, type SessionView } from "@/features/sessions/model"
import type { Connection, OwnMcpLogin } from "@/lib/api"
import { mcpLoginStopped } from "@/lib/mcp-servers"
import { hostOf } from "@/lib/scm"
import { ALERT_LABEL, requestedSecret } from "@/lib/session-alert"
import { formatRelative } from "@/lib/session-status"
import { cn } from "@/lib/utils"
import { AlertIcon } from "./alert-icon"
import { RequestedVariable } from "./requested-variable"
import type { useBrowserNotices } from "./use-alert-notices"

interface AlertsPopoverProps extends PanelProps {
  sessions: SessionView[]
  /** As contas de código que pararam. */
  accounts: Connection[]
  /** As conexões da pessoa a servidores MCP que pararam. */
  logins: OwnMcpLogin[]
  waiting: Waiting
  now: Date
  onOpen: (session: SessionView) => void
  /** Abre o formulário de variáveis com o nome que o agente pediu. */
  onSecret: (name: string) => void
  /** Leva à conta parada: às contas da pessoa ou às dos times. */
  onAccounts: (account: Connection) => void
  /** Leva às conexões a servidores MCP. */
  onMcpLogins: () => void
  notices: ReturnType<typeof useBrowserNotices>
}

/** Sino com o que precisa da pessoa: sessões de qualquer sandbox, e contas e conexões que pararam. */
export function AlertsPopover(props: AlertsPopoverProps) {
  const { ref, menu, sessions, accounts, logins, waiting, now, onOpen, onSecret, onAccounts, onMcpLogins, notices } =
    props
  const [open, setOpen] = usePanel(ref)
  const alerts = alertedSessions(sessions)
  const total = waitingTotal(waiting)
  const label = total === 0 ? "Alertas" : `Alertas: ${waitingLabel(waiting)}`
  return (
    <Popover open={open} onOpenChange={setOpen}>
      {!menu && (
        <PopoverTrigger
          render={
            <Button
              variant="ghost"
              size="sm"
              aria-label={label}
              title={label}
              className="relative text-muted-foreground pointer-coarse:h-11 pointer-coarse:min-w-11"
            >
              <BellIcon />
              <WaitingBadge count={total} />
            </Button>
          }
        />
      )}
      <PopoverContent anchor={menu} finalFocus={menu} align="end" className="w-96 max-w-[calc(100vw-1rem)] gap-0 p-0">
        <PopoverHeader className="px-3 py-2.5">
          <PopoverTitle>Precisam de você</PopoverTitle>
        </PopoverHeader>
        {alerts.length + accounts.length + logins.length === 0 ? (
          <p className="px-3 pb-3 text-muted-foreground">
            Nada por enquanto. Quando um agente pedir permissão, fizer uma pergunta, falhar ou terminar, ou alguém
            sugerir algo, a sessão aparece aqui, e também a conta de código ou a conexão a um servidor MCP que parar.
          </p>
        ) : (
          <ul className="max-h-[min(24rem,60vh)] divide-y divide-border overflow-y-auto border-t border-border">
            {accounts.map((c) => (
              <li key={c.id}>
                <AccountRow
                  account={c}
                  onOpen={() => {
                    setOpen(false)
                    onAccounts(c)
                  }}
                />
              </li>
            ))}
            {logins.map((l) => (
              <li key={l.serverId}>
                <StoppedRow
                  name={l.server}
                  label="Conexão parada"
                  onOpen={() => {
                    setOpen(false)
                    onMcpLogins()
                  }}
                >
                  {mcpLoginStopped(l)} Conecte de novo ao servidor MCP; até lá, os seus agentes ficam sem as
                  ferramentas.
                </StoppedRow>
              </li>
            ))}
            {alerts.map((s) => {
              const secret = requestedSecret(s.alert)
              return (
                <li key={s.key}>
                  <AlertRow
                    session={s}
                    now={now}
                    onOpen={() => {
                      setOpen(false)
                      onOpen(s)
                    }}
                  />
                  {secret && (
                    <div className="pr-3 pb-2.5 pl-9">
                      <RequestedVariable
                        sandboxId={s.sandboxId}
                        name={secret}
                        onSecret={() => {
                          setOpen(false)
                          onSecret(secret)
                        }}
                      />
                    </div>
                  )}
                </li>
              )
            })}
          </ul>
        )}
        {notices.supported && <NoticesField notices={notices} />}
      </PopoverContent>
    </Popover>
  )
}

const ROW =
  "grid w-full items-center gap-x-2.5 gap-y-0.5 px-3 py-2 text-left transition-colors duration-150 hover:bg-accent focus-visible:bg-accent focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-ring"

function AccountRow({ account, onOpen }: { account: Connection; onOpen: () => void }) {
  return (
    <StoppedRow name={account.name} label="Conta parada" onOpen={onOpen}>
      {account.teamId ? "Confirme a instalação do App" : "Conecte de novo"} em {hostOf(account.baseUrl)}. Até lá, as
      sandboxes e os gatilhos que a usam ficam sem acesso ao código.
    </StoppedRow>
  )
}

/** Um acesso que parou e só a pessoa refaz. */
function StoppedRow({
  name,
  label,
  onOpen,
  children,
}: {
  name: string
  label: string
  onOpen: () => void
  children: ReactNode
}) {
  return (
    <button type="button" onClick={onOpen} className={cn(ROW, "grid-cols-[auto_1fr]")}>
      <UnplugIcon aria-hidden className="size-3.5 shrink-0 text-destructive" />
      <span className="flex min-w-0 items-baseline gap-2">
        <span className="truncate font-medium">{name}</span>
        <span className="shrink-0 text-xs">{label}</span>
      </span>
      <span className="col-start-2 text-xs wrap-anywhere text-muted-foreground">{children}</span>
    </button>
  )
}

function AlertRow({ session, now, onOpen }: { session: SessionView; now: Date; onOpen: () => void }) {
  const { alert } = session
  if (!alert) {
    return null
  }
  return (
    <button type="button" onClick={onOpen} className={cn(ROW, "grid-cols-[auto_1fr_auto]")}>
      <AlertIcon kind={alert.kind} />
      <span className="flex min-w-0 items-baseline gap-2">
        <span className="truncate font-mono font-medium">{session.label}</span>
        <span aria-hidden className="shrink-0 text-xs">
          {ALERT_LABEL[alert.kind]}
        </span>
      </span>
      <span className="text-xs whitespace-nowrap text-muted-foreground">
        {alert.at && formatRelative(alert.at, now)}
      </span>
      {alert.text && (
        <span className="col-start-2 col-end-4 line-clamp-2 text-xs break-words text-muted-foreground">
          {alert.text}
        </span>
      )}
    </button>
  )
}

function NoticesField({ notices }: Pick<AlertsPopoverProps, "notices">) {
  return (
    <div className="border-t border-border px-3 py-2.5">
      <Field orientation="horizontal" data-disabled={notices.blocked}>
        <FieldContent>
          <FieldLabel htmlFor="browser-notices">Avisar fora desta aba</FieldLabel>
          <FieldDescription className="text-xs">
            {notices.blocked
              ? "O navegador bloqueou as notificações deste endereço. Libere nas permissões do site."
              : "Usa as notificações do sistema enquanto a plataforma estiver aberta."}
          </FieldDescription>
        </FieldContent>
        <Switch
          id="browser-notices"
          checked={notices.enabled}
          disabled={notices.blocked}
          onCheckedChange={(on) => void notices.setEnabled(on)}
        />
      </Field>
    </div>
  )
}

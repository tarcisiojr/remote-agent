import { useState } from "react"
import { useMutation } from "@tanstack/react-query"
import { CircleAlertIcon, CircleCheckIcon, CircleDashedIcon } from "lucide-react"
import { toast } from "sonner"

import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from "@/components/ui/alert-dialog"
import { Button } from "@/components/ui/button"
import { Spinner } from "@/components/ui/spinner"
import { api, type McpDisconnected, type McpLogin, type McpLoginStarted } from "@/lib/api"
import { leaveTo } from "@/lib/leave-to"
import { issuerHost, mcpLoginStopped } from "@/lib/mcp-servers"
import { toastError } from "@/lib/toast-error"
import { ConfirmDeleteButton } from "../confirm-delete-button"
import { HelpSwitch } from "./help-switch"
import { useRefreshProfiles } from "./use-refresh-profiles"

interface McpConnectionProps {
  serverId: string
  name: string
  login: McpLogin
  /** O servidor está pronto para receber o login da pessoa. */
  available: boolean
  /** O servidor aceita tarefas sem ninguém por perto. */
  tasks: boolean
}

/** A conexão da própria pessoa a um servidor MCP: como está, conectar e desfazer. */
export function McpConnection({ serverId, name, login, available, tasks }: McpConnectionProps) {
  const refresh = useRefreshProfiles()
  const connected = login.state === "connected"
  const setTasks = useMutation({
    mutationFn: (on: boolean) => api.setMcpLoginTasks(serverId, on),
    onSettled: refresh,
    onError: toastError("Não foi possível mudar a sua conexão"),
  })
  const Icon = connected ? CircleCheckIcon : login.state === "none" ? CircleDashedIcon : CircleAlertIcon
  const missing = login.wanted.length > 0
  return (
    <div role="group" aria-label={`Sua conexão a ${name}`} className="flex flex-col gap-3">
      <div className="flex max-w-[65ch] items-start gap-2 text-sm">
        <Icon
          aria-hidden
          className={`mt-0.5 size-4 shrink-0 ${login.state === "none" || connected ? "text-muted-foreground" : "text-destructive"}`}
        />
        <div className="flex min-w-0 flex-col gap-0.5">
          <p className="font-medium">
            {connected ? "Conectada" : login.state === "none" ? "Você não se conectou" : "Precisa autorizar de novo"}
          </p>
          <p className="text-muted-foreground">
            {connected
              ? "Só os agentes das suas sandboxes a usam. Ela para na sandbox que outra pessoa conduzir."
              : login.state === "none"
                ? "Sem a sua conta, os seus agentes recebem o servidor sem nenhuma ferramenta."
                : `${mcpLoginStopped(login)} Até lá, os seus agentes ficam sem as ferramentas.`}
          </p>
          {login.scopes.length > 0 && (
            <p className="text-muted-foreground">
              Permissões: <span className="font-mono break-words">{login.scopes.join(", ")}</span>
            </p>
          )}
          {missing && (
            <p>
              Um agente precisou também de <span className="font-mono break-words">{login.wanted.join(", ")}</span>.
              Conecte de novo para autorizar.
            </p>
          )}
        </div>
      </div>
      {login.state !== "none" && (tasks || login.unattended) && (
        <HelpSwitch
          id={`mcp-login-tasks-${serverId}`}
          label="Usar a sua conta sem ninguém por perto"
          help="Vale nas suas tarefas que começam por issue, comentário ou agendamento. Elas agem no servidor em seu nome, sem você ver."
          checked={login.unattended}
          disabled={setTasks.isPending}
          onChange={(on) => setTasks.mutate(on)}
        />
      )}
      <div className="flex flex-wrap items-center gap-1 empty:hidden">
        {available && (!connected || missing) && (
          <ConnectButton serverId={serverId} name={name} again={login.state !== "none"} />
        )}
        {login.state !== "none" && <DisconnectButton serverId={serverId} name={name} />}
      </div>
    </div>
  )
}

/** Mostra em que endereço a pessoa vai autorizar antes de sair da plataforma. */
function ConnectButton({ serverId, name, again }: { serverId: string; name: string; again: boolean }) {
  const [started, setStarted] = useState<McpLoginStarted>()
  const [open, setOpen] = useState(false)
  const connect = useMutation({
    mutationFn: () => api.connectMcp(serverId),
    onSuccess: (to) => {
      setStarted(to)
      setOpen(true)
    },
    onError: toastError("Não foi possível começar a conexão"),
  })
  return (
    <>
      <Button
        size="sm"
        className="pointer-coarse:h-11"
        aria-label={`${again ? "Conectar de novo" : "Conectar"} a ${name}`}
        disabled={connect.isPending}
        onClick={() => connect.mutate()}
      >
        {connect.isPending && <Spinner data-icon="inline-start" />}
        {again ? "Conectar de novo" : "Conectar"}
      </Button>
      <AlertDialog open={open} onOpenChange={setOpen}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>Conectar a sua conta a {name}?</AlertDialogTitle>
            <AlertDialogDescription>Você vai sair da plataforma e entrar com a sua conta em:</AlertDialogDescription>
          </AlertDialogHeader>
          {started && (
            <div className="flex flex-col gap-2 text-sm">
              <p className="rounded-md bg-muted px-3 py-2 font-mono font-medium break-all">{started.host}</p>
              {issuerHost(started.issuer) !== started.host && (
                <p className="text-muted-foreground">
                  O servidor de login é <span className="font-mono break-all">{started.issuer}</span>.
                </p>
              )}
              <p>
                {started.scopes.length > 0 ? (
                  <>
                    A plataforma vai pedir: <span className="font-mono break-words">{started.scopes.join(", ")}</span>.
                  </>
                ) : (
                  "As permissões aparecem na página dele."
                )}
              </p>
              <p className="text-muted-foreground">
                Se você não reconhece este endereço, cancele e fale com quem cuida do servidor.
              </p>
            </div>
          )}
          <AlertDialogFooter>
            <AlertDialogCancel>Cancelar</AlertDialogCancel>
            <AlertDialogAction onClick={() => started && leaveTo(started.url)}>Ir para a autorização</AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </>
  )
}

/** O que falta a pessoa fazer no servidor de login, se faltar. */
function announce(name: string, { revocation, issuer }: McpDisconnected) {
  if (revocation === "revoked") {
    toast.success(`Conexão a ${name} desfeita, e o acesso, revogado`)
    return
  }
  toast.warning(
    revocation === "failed"
      ? `Conexão a ${name} desfeita, mas o servidor de login não confirmou a revogação`
      : `Conexão a ${name} desfeita só na plataforma`,
    { description: `Revogue o acesso nas configurações da sua conta em ${issuerHost(issuer)}.` }
  )
}

function DisconnectButton({ serverId, name }: { serverId: string; name: string }) {
  const refresh = useRefreshProfiles()
  const disconnect = useMutation({
    mutationFn: () => api.disconnectMcp(serverId),
    onSuccess: (done) => {
      announce(name, done)
      return refresh()
    },
    onError: toastError("Não foi possível desfazer a conexão"),
  })
  return (
    <ConfirmDeleteButton
      label={`Desfazer a conexão a ${name}`}
      text="Desfazer conexão"
      icon={null}
      className="first:-ml-2.5"
      title={`Desfazer a sua conexão a ${name}?`}
      description="Os seus agentes perdem o acesso na hora. A plataforma apaga o token e pede ao servidor de login que o revogue."
      confirmLabel="Desfazer"
      disabled={disconnect.isPending}
      onConfirm={() => disconnect.mutate()}
    />
  )
}

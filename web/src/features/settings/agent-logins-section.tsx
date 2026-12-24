import type { ReactNode } from "react"
import { useMutation, useQueryClient } from "@tanstack/react-query"
import { CircleCheckIcon, CircleDashedIcon, CircleHelpIcon, SplitIcon, TriangleAlertIcon } from "lucide-react"
import { toast } from "sonner"

import { Button } from "@/components/ui/button"
import { Skeleton } from "@/components/ui/skeleton"
import { api, type AgentLogin } from "@/lib/api"
import { queryKeys } from "@/lib/query-keys"
import { formatRelative } from "@/lib/session-status"
import { toastError } from "@/lib/toast-error"
import { useAgentLogins } from "./agent-login-notice"
import { ConfirmDeleteButton } from "./confirm-delete-button"
import { LoadError } from "./load-error"
import { SettingsGroupBlock, SettingsSection } from "./settings-section"

const STATES = {
  apart: {
    icon: SplitIcon,
    className: "text-muted-foreground",
    text: "O login não passa de uma sandbox para outra: você entra em cada uma, e não há o que conferir.",
  },
  unchecked: {
    icon: CircleHelpIcon,
    className: "text-warning",
    text: "O login vale em todas as suas sandboxes, e este agente não informa de que conta é. Não dá para conferir.",
  },
  none: { icon: CircleDashedIcon, className: "text-muted-foreground", text: "Nenhum login guardado até agora." },
  unknown: {
    icon: CircleHelpIcon,
    className: "text-warning",
    text: "Há um login guardado, e ele não diz de que conta é. Não dá para perceber se ela mudar.",
  },
  known: { icon: CircleCheckIcon, className: "text-primary", text: "Conta conhecida" },
  asked: { icon: TriangleAlertIcon, className: "text-warning", text: "Mudou de conta, e espera a sua resposta" },
} satisfies Record<AgentLogin["state"], unknown>

const ERASED =
  "Você entra de novo na próxima sandbox que abrir, e a plataforma pode perguntar se foi você. As que estão ligadas já têm o login e podem gravá-lo de novo: suspenda as que não reconhece antes de apagar."

/** O que a pergunta diz: a troca, um login novo depois de apagado, ou algo que nem é um login. */
function askedText(login: AgentLogin) {
  if (login.odd) {
    return "No lugar do login há algo que nenhum agente grava, como um link ou um arquivo sem permissão de leitura. Só dá para apagar"
  }
  return login.fresh ? "Há um login novo, e ele espera a sua resposta" : STATES.asked.text
}

/** De que conta é o login de cada agente, e a resposta de quando ela muda. */
export function AgentLoginsSection() {
  const logins = useAgentLogins()
  const queryClient = useQueryClient()
  const options = {
    onError: toastError("Não foi possível responder"),
    onSettled: () => queryClient.invalidateQueries({ queryKey: queryKeys.agentLogins }),
  }
  const confirm = useMutation({
    ...options,
    mutationFn: (l: AgentLogin) => api.confirmAgentLogin(l.agent, l.account),
    onSuccess: () =>
      void toast.success("Conta confirmada", { description: "Retome ou crie de novo as sandboxes que não ligaram." }),
  })
  const erase = useMutation({
    ...options,
    mutationFn: (l: AgentLogin) => api.eraseAgentLogin(l.agent, l.account),
    onSuccess: (_, l) => void toast.success(`Login do ${l.name} apagado`),
  })
  const busy = confirm.isPending || erase.isPending
  const { data } = logins

  return (
    <SettingsSection
      id="agent-logins"
      title="Login dos agentes"
      description="O login de um agente vale em todas as suas sandboxes. Antes de ligar uma, a plataforma confere de que conta ele é e pergunta a você se mudou. Ela guarda só o id da conta, nunca o token nem a senha."
    >
      {logins.isError && !data && (
        <LoadError what="os logins dos agentes" error={logins.error} onRetry={() => void logins.refetch()} />
      )}
      {logins.isPending && <Skeleton className="h-24 w-full" />}
      {data && (
        <SettingsGroupBlock title="Agentes">
          {!data.confirm.value && (
            <p className="max-w-[65ch] text-sm text-pretty">
              A organização desligou a conferência: se um login mudar de conta, ninguém pergunta. O que aparece aqui
              pode estar desatualizado.
            </p>
          )}
          <ul className="flex flex-col divide-y divide-border border-y border-border">
            {data.items.map((l) => (
              <LoginRow key={l.agent} login={l}>
                {l.state === "asked" && !l.odd && (
                  <Button size="sm" className="pointer-coarse:h-11" disabled={busy} onClick={() => confirm.mutate(l)}>
                    Fui eu: usar esta conta
                  </Button>
                )}
                {(l.state === "asked" || l.state === "known" || l.state === "unknown") && (
                  <ConfirmDeleteButton
                    label={denies(l) ? `Não fui eu: apagar o login do ${l.name}` : `Apagar o login do ${l.name}`}
                    text={denies(l) ? "Não fui eu: apagar o login" : "Apagar o login"}
                    title={`Apagar o login do ${l.name}?`}
                    description={ERASED}
                    confirmLabel="Apagar o login"
                    className={denies(l) ? "" : "-ml-2"}
                    disabled={busy}
                    onConfirm={() => erase.mutate(l)}
                  />
                )}
              </LoginRow>
            ))}
          </ul>
          <p className="max-w-[65ch] text-sm text-pretty text-muted-foreground">
            A plataforma lê o id que o agente guarda junto do login, e só quando uma sandbox liga. Ela não confere o
            token com o provedor: trocar só o token, e manter o id, passa sem aviso.
          </p>
        </SettingsGroupBlock>
      )}
    </SettingsSection>
  )
}

/** Se apagar é a resposta à pergunta, ao lado da outra. */
const denies = (login: AgentLogin) => login.state === "asked" && !login.odd

function LoginRow({ login, children }: { login: AgentLogin; children: ReactNode }) {
  const { icon: Icon, className, text } = STATES[login.state]
  const asked = login.state === "asked"
  const when = asked ? login.askedAt : login.seenAt
  return (
    <li className="flex gap-3 py-3">
      <Icon aria-hidden className={`mt-0.5 size-4 shrink-0 ${className}`} />
      <div className="flex min-w-0 flex-1 flex-col gap-2">
        <div className="flex flex-col gap-0.5">
          <h4 className="text-sm font-medium">{login.name}</h4>
          <p className="max-w-[65ch] text-sm text-pretty text-muted-foreground">
            {asked ? askedText(login) : text}
            {when && login.state !== "none" && (
              <>
                {login.state === "unknown" ? " " : ". "}
                {asked ? "Percebido" : "Conferida"} {formatRelative(new Date(when), new Date())}.
              </>
            )}
          </p>
        </div>
        {(denies(login) || login.state === "known") && (
          <dl className="grid grid-cols-[auto_minmax(0,1fr)] gap-x-3 gap-y-1 text-sm">
            {asked && <Account label="Antes" value={login.previous} empty={login.fresh ? "Nenhuma" : undefined} />}
            <Account label={asked ? "Agora" : "Conta"} value={login.account} />
          </dl>
        )}
        {asked && (
          <p className="max-w-[65ch] text-sm text-pretty">
            {!login.odd && login.account && `${login.hint} `}
            {!login.odd &&
              !login.account &&
              "Se você usar este login, qualquer outro que não diga de que conta é passa sem perguntar, até você apagá-lo. "}
            Se você não trocou de conta, um agente pode ter trocado: suspenda as sandboxes ligadas que não reconhece.
          </p>
        )}
        <div className="flex flex-wrap items-center gap-2 empty:hidden">{children}</div>
      </div>
    </li>
  )
}

function Account({
  label,
  value,
  empty = "O login não diz qual é",
}: {
  label: string
  value?: string
  empty?: string
}) {
  return (
    <>
      <dt className="text-muted-foreground">{label}</dt>
      <dd className={value ? "font-mono text-xs leading-5 break-all" : ""}>{value || empty}</dd>
    </>
  )
}

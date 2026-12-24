import { useEffect, useState } from "react"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { CheckCircle2Icon, CircleDashedIcon } from "lucide-react"

import { Button } from "@/components/ui/button"
import { Skeleton } from "@/components/ui/skeleton"
import { Spinner } from "@/components/ui/spinner"
import { api, type ChatAccount, type ChatCode } from "@/lib/api"
import { queryKeys } from "@/lib/query-keys"
import { toastError } from "@/lib/toast-error"
import { ConfirmDeleteButton } from "./confirm-delete-button"
import { CopyRow } from "./copy-row"
import { LoadError } from "./load-error"
import { SettingsGroupBlock } from "./settings-section"

/** As contas de chat da pessoa. Sem um canal na organização, não aparece. */
export function ChatAccountsBlock() {
  const [waiting, setWaiting] = useState(false)
  const accounts = useQuery({
    queryKey: queryKeys.chatAccounts,
    queryFn: () => api.listChatAccounts(),
    // O código é usado no chat: a tela percebe sozinha.
    refetchInterval: waiting ? 3_000 : false,
  })
  if (accounts.isPending) return <Skeleton className="h-16 w-full max-w-xl" />
  if (accounts.isError) {
    return <LoadError what="as contas de chat" error={accounts.error} onRetry={() => void accounts.refetch()} />
  }
  const { items, content } = accounts.data
  if (items.length === 0) return null
  return (
    <SettingsGroupBlock title="Mensagem direta no chat">
      <p className="max-w-[65ch] text-sm text-muted-foreground">
        {content
          ? "Quando um agente seu precisar de você, abre um fio na sua conversa com o app. O que você responde no fio vai para aquela sessão, e a resposta do agente volta nele. Aprovar um comando ou um plano continua sendo só na sessão, e um time pode não permitir a conversa."
          : "Quando um agente seu precisar de você, chega um aviso com o link da sessão. A organização não deixa a conversa sair para o chat, então a resposta é na sessão."}
      </p>
      {content && (
        <p className="max-w-[65ch] text-sm text-muted-foreground">
          Nem todo agente informa quando está pronto para uma instrução. Com os que não informam, o fio avisa que a
          mensagem não chegou e traz o link.
        </p>
      )}
      <ul className="flex max-w-2xl flex-col divide-y divide-border border-y border-border">
        {items.map((a) => (
          <Account key={a.service} account={a} onWaiting={setWaiting} />
        ))}
      </ul>
    </SettingsGroupBlock>
  )
}

/** O botão que pediu o código some: o foco segue para ele. */
const focusOnce = (el: HTMLElement | null) => el?.focus()

function Account({ account, onWaiting }: { account: ChatAccount; onWaiting: (on: boolean) => void }) {
  const queryClient = useQueryClient()
  const [code, setCode] = useState<ChatCode | null>(null)
  const expired = useExpired(code?.expiresAt)
  const showing = !!code && !account.linked && !expired
  useEffect(() => {
    if (!showing) return
    onWaiting(true)
    return () => onWaiting(false)
  }, [showing, onWaiting])
  const generate = useMutation({
    mutationFn: () => api.createChatCode(account.service),
    onSuccess: setCode,
    onError: toastError("Não foi possível gerar o código"),
  })
  const unlink = useMutation({
    mutationFn: () => api.unlinkChatAccount(account.service),
    onSuccess: () => {
      setCode(null)
      return queryClient.invalidateQueries({ queryKey: queryKeys.chatAccounts })
    },
    onError: toastError("Não foi possível desligar a conta"),
  })
  return (
    <li className="flex flex-col gap-3 py-3">
      <div className="flex flex-wrap items-center gap-x-3 gap-y-2 text-sm">
        <span className="font-medium">{account.name}</span>
        <span role="status" className="flex min-w-0 items-center gap-1.5">
          {account.linked ? (
            <CheckCircle2Icon aria-hidden className="size-4 shrink-0 text-success" />
          ) : (
            <CircleDashedIcon aria-hidden className="size-4 shrink-0 text-muted-foreground" />
          )}
          <span className="min-w-0 break-words">
            {account.linked ? `Conta ligada${account.as ? `: ${account.as}` : ""}` : "Conta não ligada"}
            {account.linked && account.id && (
              <span className="text-muted-foreground">
                {" "}
                (ID <span className="font-mono">{account.id}</span>)
              </span>
            )}
          </span>
        </span>
        {account.linked ? (
          <ConfirmDeleteButton
            label={`Desligar a conta do ${account.name}`}
            text="Desligar"
            icon={null}
            disabled={unlink.isPending}
            title={`Desligar a conta do ${account.name}?`}
            description="Os avisos param, e o que você escrever nos fios deixa de chegar aos agentes."
            confirmLabel="Desligar"
            onConfirm={() => unlink.mutate()}
          />
        ) : (
          !showing && (
            <Button
              variant="outline"
              size="sm"
              className="ml-auto pointer-coarse:h-11"
              disabled={generate.isPending}
              onClick={() => generate.mutate()}
            >
              {generate.isPending && <Spinner data-icon="inline-start" />}
              Ligar conta
            </Button>
          )
        )}
      </div>
      {showing && (
        <div ref={focusOnce} tabIndex={-1} className="flex flex-col gap-2 outline-none">
          <p className="max-w-[65ch] text-sm">
            No {account.name}, abra uma mensagem direta com o app <span className="font-mono">{account.app}</span> e
            mande este código. Ele vale 10 minutos e uma vez; não o passe a ninguém.
          </p>
          <CopyRow label="Código" value={code.code} />
          <p className="flex items-center gap-1.5 text-xs text-muted-foreground">
            <Spinner className="size-3.5" />
            Esperando a mensagem
          </p>
        </div>
      )}
      {code && expired && !account.linked && (
        <p className="text-sm text-muted-foreground">O código venceu. Gere outro para ligar a conta.</p>
      )}
    </li>
  )
}

/** Diz quando o prazo passou, sem depender de outra renderização. */
function useExpired(at?: string) {
  const [passed, setPassed] = useState<string>()
  useEffect(() => {
    if (!at) return
    const timer = setTimeout(() => setPassed(at), Math.max(0, Date.parse(at) - Date.now()))
    return () => clearTimeout(timer)
  }, [at])
  return !!at && passed === at
}

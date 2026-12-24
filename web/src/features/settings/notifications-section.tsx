import { useState } from "react"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { CheckCircle2Icon, BellOffIcon } from "lucide-react"
import { toast } from "sonner"

import { Button } from "@/components/ui/button"
import { Field, FieldDescription, FieldGroup, FieldLabel } from "@/components/ui/field"
import { Input } from "@/components/ui/input"
import { Skeleton } from "@/components/ui/skeleton"
import { Spinner } from "@/components/ui/spinner"
import { api } from "@/lib/api"
import { queryKeys } from "@/lib/query-keys"
import { toastError } from "@/lib/toast-error"
import { ChatAccountsBlock } from "./chat-accounts-block"
import { LoadError } from "./load-error"
import { SettingsGroupBlock, SettingsSection } from "./settings-section"

/** Onde a pessoa recebe os avisos da plataforma, fora dela. */
export function NotificationsSection() {
  const queryClient = useQueryClient()
  const status = useQuery({ queryKey: queryKeys.notifications, queryFn: () => api.getNotifications() })
  const [url, setUrl] = useState("")
  const refresh = () => queryClient.invalidateQueries({ queryKey: queryKeys.notifications })

  const connect = useMutation({
    mutationFn: () => api.connectGoogleChat(url.trim()),
    onSuccess: async () => {
      setUrl("")
      await refresh()
      toast.success("Avisos ligados", { description: "Mandamos uma mensagem de boas-vindas no espaço." })
    },
    onError: toastError("Não foi possível ligar os avisos"),
  })
  const disconnect = useMutation({
    mutationFn: () => api.disconnectGoogleChat(),
    onSuccess: refresh,
    onError: toastError("Não foi possível desligar os avisos"),
  })

  return (
    <SettingsSection
      id="notifications"
      title="Avisos"
      description="Saiba, fora da plataforma, quando um agente precisa de você. O aviso traz o link da sessão, nunca a saída do terminal; o pedido do agente só vai junto se a organização deixar a conversa sair para o chat."
    >
      <div className="flex flex-col gap-8">
        <ChatAccountsBlock />
        <SettingsGroupBlock title="Espaço do Google Chat">
          <p className="max-w-[65ch] text-sm text-muted-foreground">
            Só avisos, sem resposta: também quando um agente abre um MR ou PR para revisão ou uma tarefa autônoma falha.
          </p>
          {status.isPending && <Skeleton className="h-8 w-64" />}
          {status.isError && <LoadError what="os avisos" error={status.error} onRetry={() => void status.refetch()} />}
          {status.data?.googleChat ? (
            <div className="flex flex-wrap items-center gap-3 text-sm">
              <span className="flex min-w-0 items-start gap-2">
                <CheckCircle2Icon aria-hidden className="mt-0.5 size-4 shrink-0 text-success" />
                <span>Os avisos chegam no seu espaço do Google Chat.</span>
              </span>
              <Button
                variant="outline"
                size="sm"
                className="pointer-coarse:h-11"
                onClick={() => disconnect.mutate()}
                disabled={disconnect.isPending}
              >
                <BellOffIcon data-icon="inline-start" />
                Desligar
              </Button>
            </div>
          ) : (
            status.data && (
              <form
                className="max-w-xl"
                onSubmit={(e) => {
                  e.preventDefault()
                  if (url.trim()) connect.mutate()
                }}
              >
                <FieldGroup>
                  <Field>
                    <FieldLabel htmlFor="google-chat-url">Webhook do espaço no Google Chat</FieldLabel>
                    <Input
                      id="google-chat-url"
                      type="password"
                      autoComplete="off"
                      className="font-mono"
                      placeholder="https://chat.googleapis.com/v1/spaces/…"
                      value={url}
                      onChange={(e) => setUrl(e.target.value)}
                    />
                    <FieldDescription>
                      No Google Chat, abra o espaço (pode ser só seu), vá em Apps e integrações → Webhooks → Adicionar
                      webhook e cole o endereço aqui. Ele fica no cofre e não é mostrado de novo.
                    </FieldDescription>
                  </Field>
                  <Button
                    type="submit"
                    size="sm"
                    className="self-start pointer-coarse:h-11"
                    disabled={!url.trim() || connect.isPending}
                  >
                    {connect.isPending && <Spinner data-icon="inline-start" />}
                    Ligar avisos
                  </Button>
                </FieldGroup>
              </form>
            )
          )}
        </SettingsGroupBlock>
      </div>
    </SettingsSection>
  )
}

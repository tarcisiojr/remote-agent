import { useState } from "react"
import { useQuery, useQueryClient } from "@tanstack/react-query"
import { CircleOffIcon, KeyRoundIcon, PlusIcon } from "lucide-react"

import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert"
import { Button } from "@/components/ui/button"
import { Skeleton } from "@/components/ui/skeleton"
import { useMe } from "@/features/auth/auth-gate"
import { api } from "@/lib/api"
import { allows } from "@/lib/permissions"
import { queryKeys } from "@/lib/query-keys"
import { CopyRow } from "../copy-row"
import { LoadError } from "../load-error"
import { SettingsGroupBlock, SettingsSection } from "../settings-section"
import { webhookCopy, type WebhookDraft } from "../duplicate/drafts"
import { DuplicateForm } from "../duplicate/duplicate-form"
import { useDuplicate } from "../duplicate/use-duplicate"
import { WebhookExamples } from "./webhook-examples"
import { WebhookForm } from "./webhook-form"
import { WebhookPolicyBlock } from "./webhook-policy-block"
import { WebhookRow } from "./webhook-row"

/** Um segredo que acabou de sair e não volta mais. */
interface NewSecret {
  name: string
  secret: string
  /** Trocou um que já estava em uso. */
  rotated: boolean
  /** É de uma cópia, que nasceu pausada. */
  paused?: boolean
}

/** Webhooks de saída: criar, ver a saúde e o histórico de cada um. */
export function WebhooksSection() {
  const me = useMe()
  const queryClient = useQueryClient()
  const [adding, setAdding] = useState(false)
  const [secret, setSecret] = useState<NewSecret | null>(null)
  const copy = useDuplicate<{ from: string; draft: WebhookDraft }>()
  const policy = useQuery({ queryKey: queryKeys.webhookPolicy, queryFn: () => api.getWebhookPolicy() })
  const list = useQuery({ queryKey: queryKeys.webhookList, queryFn: () => api.listWebhooks(), refetchInterval: 15_000 })
  const failed = [policy, list].find((q) => q.isError && !q.data)
  const manages = allows(me, "webhooks:manage")

  return (
    <SettingsSection
      id="webhooks"
      title="Webhooks"
      description="Avisam um programa seu quando algo acontece aqui: uma tarefa terminou, um agente espera alguém, um MR foi aberto. O aviso diz o que houve e onde, sem o texto das sessões."
    >
      {failed && (
        <LoadError
          what="os webhooks"
          error={failed.error!}
          onRetry={() => void queryClient.invalidateQueries({ queryKey: queryKeys.webhooks })}
        />
      )}
      {!failed && !(policy.data && list.data) && <Skeleton className="h-24 w-full" />}
      {policy.data && list.data && (
        <div className="flex flex-col gap-8">
          {!policy.data.enabled && (
            <Alert className="max-w-2xl">
              <CircleOffIcon />
              <AlertTitle>A organização desligou os webhooks</AlertTitle>
              <AlertDescription>
                {list.data.length > 0 && "Os que existem continuam guardados, mas nada é enviado. "}
                {manages
                  ? "Para ligar, use as regras no fim desta página."
                  : "Se você precisa de um, fale com quem administra a plataforma."}
              </AlertDescription>
            </Alert>
          )}
          {secret && <SecretNotice {...secret} onClose={() => setSecret(null)} />}
          {copy.copying && (
            <DuplicateForm
              from={copy.copying.from}
              note="O segredo não vem junto: a cópia ganha o dela. Ela nasce pausada, para você conferir o destino antes."
              focus="webhook-new-name"
              onCancel={copy.close}
            >
              <WebhookForm
                policy={policy.data}
                copy={copy.copying}
                onCancel={copy.close}
                onCreated={(created) => {
                  copy.leave()
                  setSecret({ name: created.name, secret: created.secret, rotated: false, paused: true })
                }}
              />
            </DuplicateForm>
          )}
          {adding && policy.data.enabled ? (
            <WebhookForm
              policy={policy.data}
              onCancel={() => setAdding(false)}
              onCreated={(created) => {
                setAdding(false)
                setSecret({ name: created.name, secret: created.secret, rotated: false })
              }}
            />
          ) : (
            <div hidden={!!copy.copying}>
              <SettingsGroupBlock
                title={manages ? "Todos os webhooks" : "Seus webhooks"}
                action={
                  policy.data.enabled && (
                    <Button variant="outline" size="sm" className="pointer-coarse:h-11" onClick={() => setAdding(true)}>
                      <PlusIcon data-icon="inline-start" />
                      Novo webhook
                    </Button>
                  )
                }
              >
                {list.data.length > 0 ? (
                  <ul className="flex flex-col divide-y divide-border border-y border-border">
                    {list.data.map((w) => (
                      <WebhookRow
                        key={w.id}
                        webhook={w}
                        policy={policy.data}
                        onSecret={(value) => setSecret({ name: w.name, secret: value, rotated: true })}
                        onDuplicate={
                          policy.data.enabled
                            ? (from) => copy.start({ from: w.name, draft: webhookCopy(w, list.data) }, from)
                            : undefined
                        }
                      />
                    ))}
                  </ul>
                ) : (
                  <p className="max-w-[65ch] text-sm text-muted-foreground">
                    Nenhum webhook.
                    {policy.data.enabled &&
                      " Crie um com o endereço do seu programa, envie um teste e veja o resultado no histórico dele."}
                  </p>
                )}
              </SettingsGroupBlock>
            </div>
          )}
          {(policy.data.enabled || list.data.length > 0) && <WebhookExamples />}
          {manages && <WebhookPolicyBlock key={policy.data.hosts.join()} policy={policy.data} />}
        </div>
      )}
    </SettingsSection>
  )
}

/** Leva o foco e a página até o aviso: o botão que o pediu pode ter ficado longe. */
const focusOnce = (el: HTMLElement | null) => el?.focus()

function SecretNotice({ name, secret, rotated, paused, onClose }: NewSecret & { onClose: () => void }) {
  return (
    // A chave devolve o foco ao aviso quando um segundo segredo toma o lugar do primeiro.
    <Alert key={secret} ref={focusOnce} tabIndex={-1} className="max-w-2xl scroll-mt-6 outline-none">
      <KeyRoundIcon />
      <AlertTitle>{rotated ? `Segredo novo de ${name}` : `Webhook ${name} criado`}</AlertTitle>
      <AlertDescription className="flex min-w-0 flex-col gap-3">
        <p>
          Copie o segredo agora: ele não aparece de novo. É com ele que o seu programa confere que o aviso veio daqui.
          {rotated && " O antigo continua valendo por 24 horas, para dar tempo de trocar."}
          {paused && " O webhook está pausado: ligue-o na lista quando o destino estiver pronto."}
        </p>
        <CopyRow label="Segredo" value={secret} />
        <Button variant="outline" size="sm" className="self-start pointer-coarse:h-11" onClick={onClose}>
          Já copiei
        </Button>
      </AlertDescription>
    </Alert>
  )
}

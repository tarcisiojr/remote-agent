import { useState } from "react"
import { useMutation, useQueryClient } from "@tanstack/react-query"

import { Button } from "@/components/ui/button"
import { Field, FieldContent, FieldDescription, FieldLabel } from "@/components/ui/field"
import { Spinner } from "@/components/ui/spinner"
import { Switch } from "@/components/ui/switch"
import { Textarea } from "@/components/ui/textarea"
import { api, type WebhookPolicy } from "@/lib/api"
import { queryKeys } from "@/lib/query-keys"
import { toastError } from "@/lib/toast-error"
import { parseHosts } from "@/lib/webhooks"
import { SettingsGroupBlock } from "../settings-section"

/** Regras dos webhooks de toda a organização, para quem administra. */
export function WebhookPolicyBlock({ policy }: { policy: WebhookPolicy }) {
  const queryClient = useQueryClient()
  const [text, setText] = useState(policy.hosts.join("\n"))
  const save = useMutation({
    mutationFn: (to: Partial<WebhookPolicy>) => api.setWebhookPolicy({ ...policy, ...to }),
    onSuccess: () => queryClient.invalidateQueries({ queryKey: queryKeys.webhooks }),
    onError: toastError("Não foi possível mudar as regras dos webhooks"),
  })
  const hosts = parseHosts(text)
  return (
    <SettingsGroupBlock title="Regras da organização">
      <div className="flex flex-col gap-5">
        <Field orientation="horizontal" className="max-w-[65ch]">
          <FieldContent>
            <FieldLabel htmlFor="webhooks-enabled">Deixar criar e usar webhooks</FieldLabel>
            <FieldDescription>
              Eles levam para fora da plataforma quais repositórios, tarefas e MRs existem, no alcance de quem os cria.
              Desligar para todos na hora e descarta o que esperava na fila, menos a auditoria já registrada.
            </FieldDescription>
          </FieldContent>
          <Switch
            id="webhooks-enabled"
            checked={save.isPending ? (save.variables.enabled ?? policy.enabled) : policy.enabled}
            disabled={save.isPending}
            onCheckedChange={(enabled) => save.mutate({ enabled })}
          />
        </Field>
        <form
          onSubmit={(e) => {
            e.preventDefault()
            save.mutate({ hosts })
          }}
        >
          <Field className="max-w-[65ch]">
            <FieldLabel htmlFor="webhooks-hosts">Destinos aceitos</FieldLabel>
            <Textarea
              id="webhooks-hosts"
              rows={3}
              spellCheck={false}
              autoCapitalize="none"
              placeholder={"ci.example.com\n.example.org"}
              aria-describedby="webhooks-hosts-about"
              className="max-w-sm font-mono"
              value={text}
              onChange={(e) => setText(e.target.value)}
            />
            <FieldDescription id="webhooks-hosts-about">
              Um por linha; com ponto na frente, inclui os subdomínios. Vazio aceita qualquer endereço da internet. Os
              da rede interna dependem também de quem opera a instalação.
            </FieldDescription>
            {hosts.join() !== policy.hosts.join() && (
              <Button
                type="submit"
                size="sm"
                variant="outline"
                className="w-fit! self-start pointer-coarse:h-11"
                disabled={save.isPending}
              >
                {save.isPending && <Spinner data-icon="inline-start" />}
                Salvar destinos
              </Button>
            )}
          </Field>
        </form>
      </div>
    </SettingsGroupBlock>
  )
}

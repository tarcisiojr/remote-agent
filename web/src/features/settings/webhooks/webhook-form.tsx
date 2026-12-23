import { useState } from "react"
import { useMutation, useQueryClient } from "@tanstack/react-query"

import { OptionSelect } from "@/components/option-select"
import { Button } from "@/components/ui/button"
import { Checkbox } from "@/components/ui/checkbox"
import { Field, FieldDescription, FieldGroup, FieldLabel, FieldLegend, FieldSet } from "@/components/ui/field"
import { Input } from "@/components/ui/input"
import { Spinner } from "@/components/ui/spinner"
import { useMe } from "@/features/auth/auth-gate"
import { api, type CreatedWebhook, type Webhook, type WebhookPolicy } from "@/lib/api"
import { queryKeys } from "@/lib/query-keys"
import { toastError } from "@/lib/toast-error"
import { AUDIT_EVENT, eventGroups, scopeOptions } from "@/lib/webhooks"
import type { WebhookDraft } from "../duplicate/drafts"

interface WebhookFormProps {
  policy: WebhookPolicy
  /** O webhook a editar; sem ele, cria um. De quem são os eventos não muda depois. */
  webhook?: Webhook
  /** O rascunho da cópia de outro; nasce pausada. */
  copy?: { from: string; draft: WebhookDraft }
  onCancel: () => void
  onCreated?: (webhook: CreatedWebhook) => void
  onSaved?: () => void
}

/** Nome, destino, de quem são os eventos e quais interessam. */
export function WebhookForm({ policy, webhook, copy, onCancel, onCreated, onSaved }: WebhookFormProps) {
  const queryClient = useQueryClient()
  const scopes = scopeOptions(useMe())
  const id = webhook?.id ?? "webhook-new"
  const from = webhook ?? copy?.draft
  const [name, setName] = useState(from?.name ?? "")
  const [url, setUrl] = useState(from?.url ?? "")
  // O alcance do original pode não ser mais um que a pessoa escolhe.
  const [scope, setScope] = useState((scopes.find((s) => s.value === copy?.draft.scope) ?? scopes[0]).value)
  const [picked, setEvents] = useState<string[]>(from?.events ?? [])
  const groups = eventGroups(webhook?.scope ?? scope)
  // Mudar de quem são os eventos esconde alguns: os escondidos não vão no pedido.
  const events = picked.filter((type) => type !== AUDIT_EVENT || groups.some((g) => g.organization))
  const save = useMutation({
    mutationFn: async () => {
      const fields = { name: name.trim(), url: url.trim(), events }
      if (webhook) {
        await api.updateWebhook(webhook.id, fields)
        return null
      }
      const chosen = scopes.find((s) => s.value === scope)!
      return api.createWebhook({
        ...fields,
        scope: chosen.scope,
        teamId: chosen.teamId,
        state: copy ? "paused" : undefined,
      })
    },
    onSuccess: (created) => (created ? onCreated?.(created) : onSaved?.()),
    onError: toastError(webhook ? "Não foi possível salvar o webhook" : "Não foi possível criar o webhook"),
    // Também na recusa: a organização pode ter mudado as regras agora.
    onSettled: () => queryClient.invalidateQueries({ queryKey: queryKeys.webhooks }),
  })
  const ready = name.trim() && url.trim() && events.length > 0
  return (
    <form
      aria-label={webhook ? `Editar ${webhook.name}` : copy ? `Duplicar ${copy.from}` : "Novo webhook"}
      className="max-w-xl"
      onSubmit={(e) => {
        e.preventDefault()
        if (ready && !save.isPending) save.mutate()
      }}
    >
      <FieldGroup>
        <Field>
          <FieldLabel htmlFor={`${id}-name`}>Nome</FieldLabel>
          <Input
            id={`${id}-name`}
            autoFocus
            autoComplete="off"
            maxLength={60}
            className="max-w-sm pointer-coarse:h-11"
            value={name}
            onChange={(e) => setName(e.target.value)}
          />
        </Field>
        <Field>
          <FieldLabel htmlFor={`${id}-url`}>Endereço</FieldLabel>
          <Input
            id={`${id}-url`}
            type="url"
            autoComplete="off"
            spellCheck={false}
            pattern="[hH][tT][tT][pP][sS]://.+"
            title="Um endereço que começa com https://"
            placeholder="https://ci.example.com/webhook"
            aria-describedby={`${id}-url-about`}
            className="font-mono pointer-coarse:h-11"
            value={url}
            onChange={(e) => setUrl(e.target.value)}
          />
          <FieldDescription id={`${id}-url-about`}>
            Precisa ser https e estar ao alcance da plataforma, na internet.
            {policy.hosts.length > 0 && (
              <>
                {" "}
                A organização só aceita <span className="font-mono break-words">{policy.hosts.join(", ")}</span>.
              </>
            )}
          </FieldDescription>
        </Field>
        {!webhook && scopes.length > 1 && (
          <Field>
            <FieldLabel htmlFor={`${id}-scope`}>De quem são os eventos</FieldLabel>
            <div className="max-w-sm">
              <OptionSelect id={`${id}-scope`} options={scopes} value={scope} onChange={setScope} />
            </div>
            <FieldDescription>
              {scope === "personal"
                ? "Só o que é seu. Os títulos vão junto."
                : "Os avisos mostram que uma tarefa existe, o estado, o projeto e a issue, mesmo das que você não vê na tela. Vão sem títulos nem nomes de sessão, porque o destino costuma ser lido por mais gente."}
            </FieldDescription>
          </Field>
        )}
        <FieldSet>
          <FieldLegend variant="label">Avisar quando</FieldLegend>
          <div className="grid gap-x-6 gap-y-5 sm:grid-cols-2">
            {groups.map((g) => (
              <div key={g.label} role="group" aria-label={g.label} className="flex flex-col gap-1">
                <p aria-hidden className="text-xs font-medium text-muted-foreground">
                  {g.label}
                </p>
                {g.events.map((e) => (
                  <label
                    key={e.type}
                    className="flex min-h-8 cursor-pointer items-center gap-2.5 text-sm pointer-coarse:min-h-11"
                  >
                    <Checkbox
                      checked={events.includes(e.type)}
                      onCheckedChange={(on) =>
                        setEvents(on ? [...events, e.type] : events.filter((type) => type !== e.type))
                      }
                    />
                    {e.label}
                  </label>
                ))}
              </div>
            ))}
          </div>
          {events.includes(AUDIT_EVENT) && (
            <FieldDescription>
              Leva cada ação da auditoria, com quem a fez, e sem textos digitados. Se o destino cair, a plataforma tenta
              por 72 horas e mostra aqui o que se perder. Pausar, apagar ou trocar o endereço avisa a administração e o
              próprio destino.
            </FieldDescription>
          )}
        </FieldSet>
        <div className="flex gap-2">
          <Button type="submit" size="sm" className="pointer-coarse:h-11" disabled={!ready || save.isPending}>
            {save.isPending && <Spinner data-icon="inline-start" />}
            {webhook ? "Salvar" : copy ? "Criar pausado" : "Criar webhook"}
          </Button>
          <Button type="button" size="sm" variant="ghost" className="pointer-coarse:h-11" onClick={onCancel}>
            Cancelar
          </Button>
        </div>
      </FieldGroup>
    </form>
  )
}

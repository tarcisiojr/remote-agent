import { useState } from "react"
import { useMutation, useQueryClient } from "@tanstack/react-query"

import { Button } from "@/components/ui/button"
import { Field, FieldDescription, FieldGroup, FieldLabel, FieldLegend, FieldSet } from "@/components/ui/field"
import { Input } from "@/components/ui/input"
import { Select, SelectContent, SelectGroup, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select"
import { Spinner } from "@/components/ui/spinner"
import { useMe } from "@/features/auth/auth-gate"
import { api, type ApiTokenPolicy, type CreatedApiToken } from "@/lib/api"
import { scopeResources, toScopes, validityOptions, type ScopeLevel, type ScopeResource } from "@/lib/api-tokens"
import type { TokenDraft } from "./duplicate/drafts"
import { queryKeys } from "@/lib/query-keys"
import { toastError } from "@/lib/toast-error"

const DEFAULT_DAYS = 30
const LEVELS: { value: ScopeLevel; label: string }[] = [
  { value: "none", label: "Sem acesso" },
  { value: "read", label: "Ver" },
  { value: "write", label: "Ver e alterar" },
]

interface NewApiTokenFormProps {
  policy: ApiTokenPolicy
  copy?: { from: string; draft: TokenDraft }
  onCancel: () => void
  onCreated: (token: CreatedApiToken) => void
}

/** Nome, validade e o que o token pode, tudo sem acesso até a pessoa escolher. */
export function NewApiTokenForm({ policy, copy, onCancel, onCreated }: NewApiTokenFormProps) {
  const queryClient = useQueryClient()
  const resources = scopeResources(useMe())
  const [name, setName] = useState(copy?.draft.name ?? "")
  const [days, setDays] = useState(String(Math.min(DEFAULT_DAYS, policy.maxDays)))
  const [levels, setLevels] = useState<Record<string, ScopeLevel>>(copy?.draft.levels ?? {})
  const scopes = toScopes(levels)
  const create = useMutation({
    mutationFn: () => api.createApiToken({ name: name.trim(), scopes, expiresInDays: Number(days) }),
    onSuccess: onCreated,
    onError: toastError("Não foi possível criar o token"),
    // Também na recusa: a organização pode ter desligado os tokens agora.
    onSettled: () => queryClient.invalidateQueries({ queryKey: queryKeys.apiTokens }),
  })
  const ready = name.trim() && scopes.length > 0
  const validities = validityOptions(policy)
  return (
    <form
      aria-label={copy ? `Duplicar ${copy.from}` : "Novo token"}
      className="max-w-xl"
      onSubmit={(e) => {
        e.preventDefault()
        if (ready) create.mutate()
      }}
    >
      <FieldGroup>
        <Field>
          <FieldLabel htmlFor="token-name">Nome</FieldLabel>
          <Input
            id="token-name"
            autoFocus
            autoComplete="off"
            maxLength={60}
            className="max-w-sm pointer-coarse:h-11"
            value={name}
            onChange={(e) => setName(e.target.value)}
          />
          <FieldDescription>Onde ele vai ser usado, como “CI do projeto api”.</FieldDescription>
        </Field>
        <Field>
          <FieldLabel htmlFor="token-days">Validade</FieldLabel>
          <Select items={validities} value={days} onValueChange={(v) => v && setDays(v)}>
            <SelectTrigger id="token-days" className="w-full max-w-40 pointer-coarse:h-11">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectGroup>
                {validities.map((o) => (
                  <SelectItem key={o.value} value={o.value}>
                    {o.label}
                  </SelectItem>
                ))}
              </SelectGroup>
            </SelectContent>
          </Select>
        </Field>
        <FieldSet>
          <FieldLegend variant="label">O que ele pode</FieldLegend>
          <FieldDescription>
            Escolha só o que o script usa. Com “Ver e alterar” em sandboxes, gatilhos, tarefas agendadas ou blueprints,
            ele faz agentes agirem com as suas contas e variáveis.
          </FieldDescription>
          <div className="flex flex-col divide-y divide-border border-y border-border">
            {resources.map((r) => (
              <ScopeField
                key={r.id}
                resource={r}
                value={levels[r.id] ?? "none"}
                onChange={(level) => setLevels({ ...levels, [r.id]: level })}
              />
            ))}
          </div>
        </FieldSet>
        <div className="flex gap-2">
          <Button type="submit" size="sm" className="pointer-coarse:h-11" disabled={!ready || create.isPending}>
            {create.isPending && <Spinner data-icon="inline-start" />}
            Criar token
          </Button>
          <Button type="button" size="sm" variant="ghost" className="pointer-coarse:h-11" onClick={onCancel}>
            Cancelar
          </Button>
        </div>
      </FieldGroup>
    </form>
  )
}

interface ScopeFieldProps {
  resource: ScopeResource
  value: ScopeLevel
  onChange: (level: ScopeLevel) => void
}

function ScopeField({ resource, value, onChange }: ScopeFieldProps) {
  const id = `token-scope-${resource.id}`
  const levels = resource.writable
    ? LEVELS
    : LEVELS.slice(0, 2).map((l) => (l.value === "read" && resource.verb ? { ...l, label: resource.verb } : l))
  return (
    <div className="flex items-center gap-3 py-2">
      <div className="min-w-0 flex-1">
        <label htmlFor={id} className="text-sm font-medium">
          {resource.label}
        </label>
        <p id={`${id}-hint`} className="text-xs text-pretty text-muted-foreground">
          {resource.hint}
        </p>
      </div>
      <Select items={levels} value={value} onValueChange={(v) => v && onChange(v as ScopeLevel)}>
        <SelectTrigger id={id} size="sm" aria-describedby={`${id}-hint`} className="w-36 shrink-0 pointer-coarse:h-11">
          <SelectValue />
        </SelectTrigger>
        <SelectContent>
          <SelectGroup>
            {levels.map((l) => (
              <SelectItem key={l.value} value={l.value}>
                {l.label}
              </SelectItem>
            ))}
          </SelectGroup>
        </SelectContent>
      </Select>
    </div>
  )
}

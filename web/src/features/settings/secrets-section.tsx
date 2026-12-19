import { useState } from "react"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { toast } from "sonner"

import { Button } from "@/components/ui/button"
import { Field, FieldError, FieldGroup, FieldLabel } from "@/components/ui/field"
import { Input } from "@/components/ui/input"
import { Skeleton } from "@/components/ui/skeleton"
import { api } from "@/lib/api"
import { ConfirmDeleteButton } from "./confirm-delete-button"
import { LoadError } from "./load-error"
import { SettingsSection } from "./settings-section"

const NAME = /^[A-Z_][A-Z0-9_]{0,63}$/

/** Valida o nome da variável; devolve a mensagem de erro ou null. */
export function validateSecretName(name: string): string | null {
  if (name === "" || NAME.test(name)) {
    return null
  }
  return "Use MAIÚSCULAS, números e _ (começando por letra ou _)."
}

/** Variáveis de ambiente do usuário, injetadas em todas as suas sandboxes novas. */
export function SecretsSection() {
  const queryClient = useQueryClient()
  const list = useQuery({ queryKey: ["secrets"], queryFn: () => api.listSecrets() })
  const [name, setName] = useState("")
  const [value, setValue] = useState("")
  const nameError = validateSecretName(name)

  const save = useMutation({
    mutationFn: () => api.putSecret(name, value),
    onSuccess: async () => {
      toast.success(`${name} salva`)
      setName("")
      setValue("")
      await queryClient.invalidateQueries({ queryKey: ["secrets"] })
    },
    onError: (err) => toast.error("Não foi possível salvar", { description: err.message }),
  })
  const remove = useMutation({
    mutationFn: (n: string) => api.deleteSecret(n),
    onSuccess: () => queryClient.invalidateQueries({ queryKey: ["secrets"] }),
    onError: (err) => toast.error("Não foi possível remover", { description: err.message }),
  })

  return (
    <SettingsSection
      title="Variáveis de ambiente"
      description="Tokens e configurações que o agente precisa (ex.: NPM_TOKEN). Entram nas sandboxes criadas depois de salvas. Os valores ficam no cofre e não são mostrados de novo."
    >
      {list.isPending && <Skeleton className="h-16 w-full max-w-md" />}
      {list.isError && <LoadError what="as variáveis" error={list.error} onRetry={() => void list.refetch()} />}
      {list.data?.length === 0 && (
        <p className="text-sm text-muted-foreground">Nenhuma variável ainda. As que você salvar valem para as próximas sandboxes.</p>
      )}
      {!!list.data?.length && (
        <ul className="flex max-w-md flex-col divide-y divide-border border-y border-border">
          {list.data.map((n) => (
            <li key={n} className="flex items-center gap-3 py-1.5">
              <span className="font-mono text-sm">{n}</span>
              <span className="text-xs text-muted-foreground">valor oculto</span>
              <ConfirmDeleteButton
                label={`Remover ${n}`}
                title={`Remover ${n}?`}
                description="O valor é apagado do cofre. As próximas sandboxes nascem sem esta variável."
                confirmLabel="Remover"
                disabled={remove.isPending}
                onConfirm={() => remove.mutate(n)}
              />
            </li>
          ))}
        </ul>
      )}
      <form
        className="max-w-md"
        onSubmit={(e) => {
          e.preventDefault()
          if (name && value && !nameError) save.mutate()
        }}
      >
        <FieldGroup className="sm:flex-row sm:items-start">
          <Field data-invalid={nameError ? true : undefined}>
            <FieldLabel htmlFor="secret-name">Nome</FieldLabel>
            <Input
              id="secret-name"
              className="font-mono"
              placeholder="NPM_TOKEN"
              value={name}
              onChange={(e) => setName(e.target.value.toUpperCase())}
              aria-invalid={nameError ? true : undefined}
            />
            {nameError && <FieldError>{nameError}</FieldError>}
          </Field>
          <Field>
            <FieldLabel htmlFor="secret-value">Valor</FieldLabel>
            <Input
              id="secret-value"
              type="password"
              autoComplete="off"
              className="font-mono"
              value={value}
              onChange={(e) => setValue(e.target.value)}
            />
          </Field>
          <Button type="submit" className="self-start pointer-coarse:h-11 sm:mt-7" disabled={!name || !value || !!nameError || save.isPending}>
            Salvar
          </Button>
        </FieldGroup>
      </form>
    </SettingsSection>
  )
}

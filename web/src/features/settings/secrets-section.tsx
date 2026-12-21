import { useState } from "react"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { PencilIcon } from "lucide-react"
import { toast } from "sonner"

import { Button } from "@/components/ui/button"
import { Field, FieldError, FieldGroup, FieldLabel } from "@/components/ui/field"
import { Input } from "@/components/ui/input"
import { Skeleton } from "@/components/ui/skeleton"
import { api } from "@/lib/api"
import { ConfirmDeleteButton } from "./confirm-delete-button"
import { LoadError } from "./load-error"
import { SettingsSection } from "./settings-section"
import { queryKeys } from "@/lib/query-keys"
import { toastError } from "@/lib/toast-error"

const NAME = /^[A-Z_][A-Z0-9_]{0,63}$/

/** Valida o nome da variável; devolve a mensagem de erro ou null. */
export function validateSecretName(name: string): string | null {
  if (name === "" || NAME.test(name)) {
    return null
  }
  return "Use MAIÚSCULAS, números e _ (começando por letra ou _)."
}

/** Variáveis de ambiente do usuário, injetadas nas sandboxes novas e entregues às ligadas. */
export function SecretsSection({ initialName = "" }: { initialName?: string }) {
  const queryClient = useQueryClient()
  const list = useQuery({
    queryKey: queryKeys.secrets,
    queryFn: () => api.listSecrets(),
  })
  const [name, setName] = useState(initialName)
  const [value, setValue] = useState("")
  const nameError = validateSecretName(name)

  const save = useMutation({
    mutationFn: () => api.putSecret(name, value),
    onSuccess: async () => {
      toast.success(`${name} salva`)
      setName("")
      setValue("")
      await queryClient.invalidateQueries({ queryKey: queryKeys.secrets })
    },
    onError: toastError("Não foi possível salvar"),
  })
  const remove = useMutation({
    mutationFn: (n: string) => api.deleteSecret(n),
    onSuccess: () => queryClient.invalidateQueries({ queryKey: queryKeys.secrets }),
    onError: toastError("Não foi possível remover"),
  })

  return (
    <SettingsSection
      id="secrets"
      title="Variáveis de ambiente"
      description="Tokens e configurações de que o agente precisa. Ao salvar, chegam também às sandboxes ligadas, e o agente que pediu a variável é avisado. Os valores ficam no cofre e não são mostrados de novo."
    >
      {list.isPending && <Skeleton className="h-16 w-full max-w-md" />}
      {list.isError && <LoadError what="as variáveis" error={list.error} onRetry={() => void list.refetch()} />}
      {list.data?.length === 0 && <p className="text-sm text-muted-foreground">Nenhuma variável salva.</p>}
      {!!list.data?.length && (
        <ul className="flex max-w-md flex-col divide-y divide-border border-y border-border">
          {list.data.map((n) => (
            <SecretRow key={n} name={n} removing={remove.isPending} onRemove={() => remove.mutate(n)} />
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
              name="secret-name"
              autoComplete="off"
              autoCapitalize="characters"
              spellCheck={false}
              data-1p-ignore
              data-lpignore="true"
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
              name="secret-value"
              type="password"
              // "off" não impede o navegador de pôr a senha de login aqui; "new-password" impede.
              autoComplete="new-password"
              autoFocus={!!initialName}
              data-1p-ignore
              data-lpignore="true"
              className="font-mono"
              value={value}
              onChange={(e) => setValue(e.target.value)}
            />
          </Field>
          <Button
            type="submit"
            className="self-start sm:mt-7 pointer-coarse:h-11"
            disabled={!name || !value || !!nameError || save.isPending}
          >
            Salvar
          </Button>
        </FieldGroup>
      </form>
    </SettingsSection>
  )
}

/** Uma variável salva. O valor não volta do cofre: editar é informar outro. */
function SecretRow({ name, removing, onRemove }: { name: string; removing: boolean; onRemove: () => void }) {
  const [editing, setEditing] = useState(false)
  const [value, setValue] = useState("")
  const close = () => {
    setEditing(false)
    setValue("")
  }
  const save = useMutation({
    mutationFn: () => api.putSecret(name, value),
    onSuccess: () => {
      toast.success(`${name} atualizada`, { description: "O valor novo chega também às sandboxes ligadas." })
      close()
    },
    onError: toastError("Não foi possível salvar"),
  })

  if (editing) {
    return (
      <li className="py-2.5">
        <form
          className="flex flex-col gap-2"
          onSubmit={(e) => {
            e.preventDefault()
            if (value) save.mutate()
          }}
          onKeyDown={(e) => e.key === "Escape" && close()}
        >
          <Field>
            <FieldLabel htmlFor={`secret-${name}`}>
              Novo valor de <span className="font-mono">{name}</span>
            </FieldLabel>
            <Input
              id={`secret-${name}`}
              type="password"
              autoComplete="new-password"
              autoFocus
              data-1p-ignore
              data-lpignore="true"
              className="font-mono"
              value={value}
              onChange={(e) => setValue(e.target.value)}
            />
          </Field>
          <div className="flex gap-2">
            <Button type="submit" size="sm" className="pointer-coarse:h-11" disabled={!value || save.isPending}>
              Salvar
            </Button>
            <Button type="button" size="sm" variant="ghost" className="pointer-coarse:h-11" onClick={close}>
              Cancelar
            </Button>
          </div>
        </form>
      </li>
    )
  }
  return (
    <li className="flex items-center gap-3 py-1.5">
      <span className="min-w-0 truncate font-mono text-sm">{name}</span>
      <span className="shrink-0 text-xs text-muted-foreground">valor oculto</span>
      <div className="ml-auto flex shrink-0 items-center gap-1">
        <Button
          variant="ghost"
          size="icon-sm"
          className="pointer-coarse:size-11"
          aria-label={`Editar ${name}`}
          title="Editar"
          onClick={() => setEditing(true)}
        >
          <PencilIcon />
        </Button>
        <ConfirmDeleteButton
          label={`Remover ${name}`}
          title={`Remover ${name}?`}
          description="O valor é apagado do cofre. As próximas sandboxes nascem sem esta variável; as ligadas a perdem ao ser suspensas e retomadas."
          confirmLabel="Remover"
          disabled={removing}
          onConfirm={onRemove}
        />
      </div>
    </li>
  )
}

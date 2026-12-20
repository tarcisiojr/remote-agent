import { useState, type ReactElement } from "react"
import { useMutation, useQueryClient } from "@tanstack/react-query"

import { Button } from "@/components/ui/button"
import { Field, FieldDescription, FieldError, FieldGroup, FieldLabel } from "@/components/ui/field"
import { Input } from "@/components/ui/input"
import { Popover, PopoverContent, PopoverTrigger } from "@/components/ui/popover"
import { Spinner } from "@/components/ui/spinner"
import { api } from "@/lib/api"
import { queryKeys } from "@/lib/query-keys"
import { toastError } from "@/lib/toast-error"

const NAME_PATTERN = /^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$/

/** Valida o nome opcional da sessão; devolve a mensagem de erro ou null. */
export function validateSessionName(name: string): string | null {
  if (name === "" || NAME_PATTERN.test(name)) {
    return null
  }
  return "Use letras minúsculas, números e hífens (sem hífen no começo ou no fim)."
}

/**
 * Cria uma sessão numa sandbox. Inline num popover, sem modal: o nome é
 * opcional e Enter confirma.
 */
export function NewSessionPopover({
  sandboxId,
  trigger,
  onCreated,
}: {
  sandboxId: string
  trigger: ReactElement
  onCreated: (sandboxId: string, name: string) => void
}) {
  const [open, setOpen] = useState(false)
  const [name, setName] = useState("")
  const queryClient = useQueryClient()
  const validation = validateSessionName(name)

  const create = useMutation({
    mutationFn: () => api.createSession(sandboxId, name || undefined),
    onSuccess: async (result) => {
      await queryClient.invalidateQueries({ queryKey: queryKeys.sandboxes })
      setOpen(false)
      setName("")
      onCreated(sandboxId, result.name)
    },
    onError: toastError("Não foi possível criar a sessão"),
  })

  const submit = (event: { preventDefault(): void }) => {
    event.preventDefault()
    if (!validation) {
      create.mutate()
    }
  }

  const inputId = `new-session-${sandboxId}`
  return (
    <Popover open={open} onOpenChange={setOpen}>
      <PopoverTrigger render={trigger} />
      <PopoverContent aria-label="Nova sessão" align="start" className="w-72">
        <form onSubmit={submit}>
          <FieldGroup>
            <Field data-invalid={validation ? true : undefined}>
              <FieldLabel htmlFor={inputId}>Nova sessão em {sandboxId}</FieldLabel>
              <Input
                id={inputId}
                autoFocus
                placeholder="ex.: fix-auth"
                className="font-mono"
                value={name}
                onChange={(e) => setName(e.target.value.toLowerCase())}
                aria-invalid={validation ? true : undefined}
              />
              {validation ? (
                <FieldError>{validation}</FieldError>
              ) : (
                <FieldDescription>Opcional. Sem nome, a sandbox escolhe um.</FieldDescription>
              )}
            </Field>
            <Button type="submit" size="sm" disabled={!!validation || create.isPending}>
              {create.isPending && <Spinner data-icon="inline-start" />}
              Criar sessão
            </Button>
          </FieldGroup>
        </form>
      </PopoverContent>
    </Popover>
  )
}

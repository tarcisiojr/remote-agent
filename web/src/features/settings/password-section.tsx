import { useState } from "react"
import { useMutation, useQueryClient } from "@tanstack/react-query"
import { toast } from "sonner"

import { Button } from "@/components/ui/button"
import { Field, FieldDescription, FieldGroup, FieldLabel } from "@/components/ui/field"
import { Spinner } from "@/components/ui/spinner"
import { MIN_PASSWORD, PasswordInput } from "@/features/auth/password-input"
import { api } from "@/lib/api"
import { queryKeys } from "@/lib/query-keys"
import { DropAccessField, droppedText, useStandingAccess } from "./drop-access-field"
import { SecondFactorBlock } from "./second-factor-block"
import { SettingsGroupBlock, SettingsSection } from "./settings-section"
import { toastError } from "@/lib/toast-error"

/** A própria senha e o segundo fator, nas contas da plataforma. */
export function PasswordSection() {
  const [current, setCurrent] = useState("")
  const [next, setNext] = useState("")
  const [dropAccess, setDropAccess] = useState(false)
  const queryClient = useQueryClient()
  const access = useStandingAccess()
  const save = useMutation({
    mutationFn: () => api.changePassword(current, next, dropAccess),
    onSuccess: () => {
      setCurrent("")
      setNext("")
      setDropAccess(false)
      if (dropAccess) {
        void queryClient.invalidateQueries({ queryKey: queryKeys.apiTokens })
        void queryClient.invalidateQueries({ queryKey: queryKeys.chatAccounts })
      }
      toast.success("Senha trocada", {
        description: dropAccess ? droppedText(access) : "Os outros navegadores em que você entrou foram desconectados.",
      })
    },
    onError: toastError("Não foi possível trocar a senha"),
  })
  const ready = current && next.length >= MIN_PASSWORD
  return (
    <SettingsSection
      id="password"
      title="Senha e segundo fator"
      description="Como você prova que é você ao entrar. Ao trocar a senha, os outros navegadores saem da conta."
    >
      <SecondFactorBlock access={access} />
      <SettingsGroupBlock title="Trocar a senha">
        <form
          className="max-w-sm"
          onSubmit={(e) => {
            e.preventDefault()
            if (ready) save.mutate()
          }}
        >
          <FieldGroup>
            <Field>
              <FieldLabel htmlFor="password-current">Senha atual</FieldLabel>
              <PasswordInput
                id="password-current"
                autoComplete="current-password"
                value={current}
                onChange={(e) => setCurrent(e.target.value)}
              />
            </Field>
            <Field>
              <FieldLabel htmlFor="password-next">Nova senha</FieldLabel>
              <PasswordInput
                id="password-next"
                autoComplete="new-password"
                value={next}
                onChange={(e) => setNext(e.target.value)}
              />
              <FieldDescription>Pelo menos {MIN_PASSWORD} caracteres.</FieldDescription>
            </Field>
            <DropAccessField
              id="password-drop-access"
              access={access}
              checked={dropAccess}
              onChange={setDropAccess}
              why="Trocar a senha não os corta."
            />
            <Button
              type="submit"
              size="sm"
              className="self-start pointer-coarse:h-11"
              disabled={!ready || save.isPending}
            >
              {save.isPending && <Spinner data-icon="inline-start" />}
              Trocar senha
            </Button>
          </FieldGroup>
        </form>
      </SettingsGroupBlock>
    </SettingsSection>
  )
}

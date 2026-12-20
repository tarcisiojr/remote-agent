import { useState } from "react"
import { useMutation } from "@tanstack/react-query"
import { toast } from "sonner"

import { Button } from "@/components/ui/button"
import { Field, FieldDescription, FieldGroup, FieldLabel } from "@/components/ui/field"
import { Spinner } from "@/components/ui/spinner"
import { MIN_PASSWORD, PasswordInput } from "@/features/auth/password-input"
import { api } from "@/lib/api"
import { SettingsSection } from "./settings-section"
import { toastError } from "@/lib/toast-error"

/** Troca da própria senha, nas contas da plataforma. */
export function PasswordSection() {
  const [current, setCurrent] = useState("")
  const [next, setNext] = useState("")
  const save = useMutation({
    mutationFn: () => api.changePassword(current, next),
    onSuccess: () => {
      setCurrent("")
      setNext("")
      toast.success("Senha trocada", { description: "Os outros navegadores em que você entrou foram desconectados." })
    },
    onError: toastError("Não foi possível trocar a senha"),
  })
  const ready = current && next.length >= MIN_PASSWORD
  return (
    <SettingsSection
      id="password"
      title="Senha"
      description="A senha da sua conta nesta plataforma. Ao trocar, os outros navegadores saem da conta."
    >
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
    </SettingsSection>
  )
}

import { useState } from "react"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { toast } from "sonner"

import { Button } from "@/components/ui/button"
import { Checkbox } from "@/components/ui/checkbox"
import { Field, FieldContent, FieldDescription, FieldGroup, FieldLabel } from "@/components/ui/field"
import { Spinner } from "@/components/ui/spinner"
import { MIN_PASSWORD, PasswordInput } from "@/features/auth/password-input"
import { api } from "@/lib/api"
import { queryKeys } from "@/lib/query-keys"
import { SecondFactorBlock } from "./second-factor-block"
import { SettingsGroupBlock, SettingsSection } from "./settings-section"
import { toastError } from "@/lib/toast-error"

/** A própria senha e o segundo fator, nas contas da plataforma. */
export function PasswordSection() {
  const [current, setCurrent] = useState("")
  const [next, setNext] = useState("")
  const [revokeTokens, setRevokeTokens] = useState(false)
  const queryClient = useQueryClient()
  const tokens = useQuery({ queryKey: queryKeys.myApiTokens, queryFn: () => api.listApiTokens() })
  const save = useMutation({
    mutationFn: () => api.changePassword(current, next, revokeTokens),
    onSuccess: () => {
      setCurrent("")
      setNext("")
      setRevokeTokens(false)
      if (revokeTokens) void queryClient.invalidateQueries({ queryKey: queryKeys.apiTokens })
      toast.success("Senha trocada", {
        description: revokeTokens
          ? "Os outros navegadores foram desconectados, e os seus tokens de API, apagados."
          : "Os outros navegadores em que você entrou foram desconectados.",
      })
    },
    onError: toastError("Não foi possível trocar a senha"),
  })
  // Se a lista não vier, a opção aparece assim mesmo: é a chance de cortar um acesso.
  const hasTokens = tokens.isError || (tokens.data?.length ?? 0) > 0
  const ready = current && next.length >= MIN_PASSWORD
  return (
    <SettingsSection
      id="password"
      title="Senha e segundo fator"
      description="Como você prova que é você ao entrar. Ao trocar a senha, os outros navegadores saem da conta."
    >
      <SecondFactorBlock hasTokens={hasTokens} />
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
            {hasTokens && (
              <Field orientation="horizontal">
                <Checkbox
                  id="password-revoke-tokens"
                  checked={revokeTokens}
                  onCheckedChange={(checked) => setRevokeTokens(checked)}
                />
                <FieldContent>
                  <FieldLabel htmlFor="password-revoke-tokens">Apagar também os meus tokens de API</FieldLabel>
                  <FieldDescription>
                    Marque se outra pessoa pode ter usado a sua senha: ela pode ter criado um. Os scripts que usam os
                    seus tokens param.
                  </FieldDescription>
                </FieldContent>
              </Field>
            )}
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

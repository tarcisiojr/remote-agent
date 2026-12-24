import { useState } from "react"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"

import { Button } from "@/components/ui/button"
import { Field, FieldContent, FieldDescription, FieldLabel } from "@/components/ui/field"
import { Input } from "@/components/ui/input"
import { Skeleton } from "@/components/ui/skeleton"
import { Spinner } from "@/components/ui/spinner"
import { Switch } from "@/components/ui/switch"
import { api, type ApiTokenPolicy } from "@/lib/api"
import { queryKeys } from "@/lib/query-keys"
import { toastError } from "@/lib/toast-error"
import { ApiTokenList } from "./api-token-list"
import { LoadError } from "./load-error"
import { SettingsGroupBlock } from "./settings-section"

const MAX_DAYS = 365

/** Regras dos tokens de API e os de todas as pessoas, para quem administra. */
export function ApiTokensBlock() {
  const queryClient = useQueryClient()
  const policy = useQuery({ queryKey: queryKeys.apiTokenPolicy, queryFn: () => api.getApiTokenPolicy() })
  const all = useQuery({ queryKey: queryKeys.allApiTokens, queryFn: () => api.listAllApiTokens() })
  const failed = [policy, all].find((q) => q.isError)
  return (
    <SettingsGroupBlock title="Tokens de API">
      {failed && (
        <LoadError
          what="os tokens de API"
          error={failed.error!}
          onRetry={() => void queryClient.invalidateQueries({ queryKey: queryKeys.apiTokens })}
        />
      )}
      {!failed && !(policy.data && all.data) && <Skeleton className="h-24 w-full" />}
      {!failed && policy.data && all.data && (
        <div className="flex flex-col gap-5">
          <PolicyFields policy={policy.data} />
          {all.data.length > 0 ? (
            <ApiTokenList tokens={all.data} showOwner />
          ) : (
            <p className="text-sm text-muted-foreground">Ninguém criou um token ainda.</p>
          )}
        </div>
      )}
    </SettingsGroupBlock>
  )
}

function PolicyFields({ policy }: { policy: ApiTokenPolicy }) {
  const queryClient = useQueryClient()
  const save = useMutation({
    mutationFn: (to: Partial<ApiTokenPolicy>) => api.setApiTokenPolicy({ ...policy, ...to }),
    onSuccess: () => queryClient.invalidateQueries({ queryKey: queryKeys.apiTokens }),
    onError: toastError("Não foi possível mudar as regras dos tokens"),
  })
  return (
    <>
      <Field orientation="horizontal" className="max-w-[65ch]">
        <FieldContent>
          <FieldLabel htmlFor="tokens-enabled">Deixar criar e usar tokens</FieldLabel>
          <FieldDescription>
            Um token age como a pessoa, sem navegador. Desligar recusa todos na hora; ao ligar de novo, os que não
            venceram voltam a valer.
          </FieldDescription>
        </FieldContent>
        <Switch
          id="tokens-enabled"
          checked={save.isPending ? (save.variables.enabled ?? policy.enabled) : policy.enabled}
          disabled={save.isPending}
          onCheckedChange={(enabled) => save.mutate({ enabled })}
        />
      </Field>
      {/* A chave recomeça o campo quando o valor guardado muda. */}
      <DaysField
        key={`max-${policy.maxDays}`}
        id="tokens-max-days"
        label="Validade máxima, em dias"
        description={`De 1 a ${MAX_DAYS}, contada da criação. Encurtar vale também para os tokens que já existem.`}
        value={policy.maxDays}
        min={1}
        saving={save.isPending}
        onSave={(maxDays) => save.mutate({ maxDays })}
      />
      <DaysField
        key={`login-${policy.loginDays}`}
        id="tokens-login-days"
        label="Exigir login a cada quantos dias"
        description="Vale para os tokens e para a conversa pelo chat, mesmo com os tokens desligados. Para quem entra por SSO ou outro provedor: sem entrar nesse prazo, os dois param até a pessoa voltar. Continuar conectado não conta como entrar: se o login durar esse prazo ou mais, é preciso sair e entrar de novo. Zero desliga. Sem o SCIM, a plataforma não fica sabendo quando alguém sai da empresa; para cortar na hora, bloqueie a pessoa em Pessoas."
        value={policy.loginDays}
        min={0}
        saving={save.isPending}
        onSave={(loginDays) => save.mutate({ loginDays })}
      />
    </>
  )
}

interface DaysFieldProps {
  id: string
  label: string
  description: string
  value: number
  min: number
  saving: boolean
  onSave: (days: number) => void
}

/** Um prazo em dias, com o botão de salvar só quando ele muda. */
function DaysField({ id, label, description, value, min, saving, onSave }: DaysFieldProps) {
  const [text, setText] = useState(String(value))
  const days = Number(text)
  const valid = text !== "" && Number.isInteger(days) && days >= min && days <= MAX_DAYS
  return (
    <form
      onSubmit={(e) => {
        e.preventDefault()
        if (valid) onSave(days)
      }}
    >
      <Field className="max-w-[65ch]">
        <FieldLabel htmlFor={id}>{label}</FieldLabel>
        <div className="flex items-center gap-2">
          <Input
            id={id}
            type="number"
            inputMode="numeric"
            required
            min={min}
            max={MAX_DAYS}
            aria-describedby={`${id}-about`}
            className="max-w-28 tabular-nums pointer-coarse:h-11"
            value={text}
            onChange={(e) => setText(e.target.value)}
          />
          {text !== String(value) && (
            <Button
              type="submit"
              size="sm"
              variant="outline"
              className="pointer-coarse:h-11"
              disabled={!valid || saving}
            >
              {saving && <Spinner data-icon="inline-start" />}
              Salvar
            </Button>
          )}
        </div>
        <FieldDescription id={`${id}-about`}>{description}</FieldDescription>
      </Field>
    </form>
  )
}

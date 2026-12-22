import { useState } from "react"
import { useQuery, useQueryClient } from "@tanstack/react-query"
import { CircleOffIcon, KeyRoundIcon, PlusIcon } from "lucide-react"

import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert"
import { Button } from "@/components/ui/button"
import { Skeleton } from "@/components/ui/skeleton"
import { useMe } from "@/features/auth/auth-gate"
import { api, type CreatedApiToken } from "@/lib/api"
import { scopeResources } from "@/lib/api-tokens"
import { allows } from "@/lib/permissions"
import { queryKeys } from "@/lib/query-keys"
import { ApiTokenList } from "./api-token-list"
import { CopyRow } from "./copy-row"
import { tokenCopy, type TokenDraft } from "./duplicate/drafts"
import { DuplicateForm } from "./duplicate/duplicate-form"
import { useDuplicate } from "./duplicate/use-duplicate"
import { LoadError } from "./load-error"
import { NewApiTokenForm } from "./new-api-token-form"
import { SettingsGroupBlock, SettingsSection } from "./settings-section"

/** Leva o foco ao aviso quando ele surge: o botão que o pediu sai da tela. */
const focusOnce = (el: HTMLElement | null) => el?.focus()

/** Tokens de API da própria pessoa: criar, copiar uma vez e revogar. */
export function ApiTokensSection() {
  const me = useMe()
  const queryClient = useQueryClient()
  const [adding, setAdding] = useState(false)
  const [created, setCreated] = useState<CreatedApiToken | null>(null)
  const copy = useDuplicate<{ from: string; draft: TokenDraft }>()
  const policy = useQuery({ queryKey: queryKeys.apiTokenPolicy, queryFn: () => api.getApiTokenPolicy() })
  const list = useQuery({ queryKey: queryKeys.myApiTokens, queryFn: () => api.listApiTokens() })
  const failed = [policy, list].find((q) => q.isError)
  const ready = policy.data && list.data

  return (
    <SettingsSection
      id="tokens"
      title="Tokens de API"
      description="Para um script ou job de CI usar a plataforma no seu lugar. O token pode no máximo o que você pode, só no que você escolher, e nunca abre o terminal nem vê seus segredos."
    >
      {failed && (
        <LoadError
          what="os tokens"
          error={failed.error!}
          onRetry={() => void queryClient.invalidateQueries({ queryKey: queryKeys.apiTokens })}
        />
      )}
      {!failed && !ready && <Skeleton className="h-24 w-full" />}
      {!failed && ready && (
        <>
          {!policy.data.enabled && (
            <Alert className="max-w-2xl">
              <CircleOffIcon />
              <AlertTitle>A organização desligou os tokens de API</AlertTitle>
              <AlertDescription>
                {list.data.length > 0 ? "Os seus continuam guardados, mas a API os recusa. " : ""}
                {allows(me, "access:manage")
                  ? "Para ligar, abra Acesso, nas configurações da empresa."
                  : "Se você precisa de um, fale com quem administra a plataforma."}
              </AlertDescription>
            </Alert>
          )}
          {created && (
            <Alert ref={focusOnce} tabIndex={-1} className="max-w-2xl outline-none">
              <KeyRoundIcon />
              <AlertTitle>Token {created.name} criado</AlertTitle>
              <AlertDescription className="flex min-w-0 flex-col gap-3">
                <p>Copie agora e guarde onde a sua ferramenta guarda segredos. Ele não aparece de novo.</p>
                <CopyRow label="Token" value={created.secret} />
                <Button
                  variant="outline"
                  size="sm"
                  className="self-start pointer-coarse:h-11"
                  onClick={() => setCreated(null)}
                >
                  Já copiei
                </Button>
              </AlertDescription>
            </Alert>
          )}
          {copy.copying && (
            <DuplicateForm
              from={copy.copying.from}
              note="A cópia ganha um valor próprio e só leva o que você ainda pode dar. Escolha a validade dela."
              focus="token-name"
              onCancel={copy.close}
            >
              <NewApiTokenForm
                policy={policy.data}
                copy={copy.copying}
                onCancel={copy.close}
                onCreated={(token) => {
                  copy.leave()
                  setCreated(token)
                }}
              />
            </DuplicateForm>
          )}
          {adding && policy.data.enabled ? (
            <NewApiTokenForm
              policy={policy.data}
              onCancel={() => setAdding(false)}
              onCreated={(token) => {
                setAdding(false)
                setCreated(token)
              }}
            />
          ) : (
            <div hidden={!!copy.copying}>
              <SettingsGroupBlock
                title="Seus tokens"
                action={
                  policy.data.enabled && (
                    <Button variant="outline" size="sm" className="pointer-coarse:h-11" onClick={() => setAdding(true)}>
                      <PlusIcon data-icon="inline-start" />
                      Novo token
                    </Button>
                  )
                }
              >
                {list.data.length > 0 ? (
                  <ApiTokenList
                    tokens={list.data}
                    onDuplicate={
                      policy.data.enabled
                        ? (t, from) =>
                            copy.start({ from: t.name, draft: tokenCopy(t, list.data, scopeResources(me)) }, from)
                        : undefined
                    }
                  />
                ) : (
                  <p className="max-w-[65ch] text-sm text-muted-foreground">
                    Nenhum token.
                    {policy.data.enabled &&
                      " Crie um para cada uso: assim dá para revogar um sem parar os outros, e a auditoria diz qual deles agiu."}
                  </p>
                )}
              </SettingsGroupBlock>
            </div>
          )}
        </>
      )}
    </SettingsSection>
  )
}

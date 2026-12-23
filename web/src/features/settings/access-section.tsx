import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"

import { Field, FieldContent, FieldDescription, FieldLabel } from "@/components/ui/field"
import { Skeleton } from "@/components/ui/skeleton"
import { Switch } from "@/components/ui/switch"
import { api, type Access } from "@/lib/api"
import { CodeAppsBlock } from "./code-apps-block"
import { ApiTokensBlock } from "./api-tokens-block"
import { LoadError } from "./load-error"
import { DirectoryBlock } from "./directory-block"
import { LoginGroupsBlock } from "./login-groups-block"
import { LoginProvidersBlock } from "./login-providers-block"
import { PeopleBlock } from "./people-block"
import { SettingsGroupBlock, SettingsSection } from "./settings-section"
import { queryKeys } from "@/lib/query-keys"
import { toastError } from "@/lib/toast-error"

/** Formas de entrar na plataforma e quem tem acesso; só para administradores. */
export function AccessSection() {
  const access = useQuery({ queryKey: queryKeys.access, queryFn: () => api.getAccess() })
  return (
    <SettingsSection
      id="access"
      title="Acesso"
      description="Como as pessoas entram na plataforma, quem já tem conta e o que cada uma pode fazer."
    >
      {access.isPending && <Skeleton className="h-40 w-full" />}
      {access.isError && <LoadError what="os acessos" error={access.error} onRetry={() => void access.refetch()} />}
      {access.data && (
        <div className="flex flex-col gap-8">
          <SettingsGroupBlock title="Formas de entrar">
            {access.data.sso && (
              <p className="max-w-[65ch] text-sm text-muted-foreground">
                O SSO definido na instalação está sempre ligado. As formas abaixo se somam a ele.
              </p>
            )}
            <LocalLogin access={access.data} />
          </SettingsGroupBlock>
          <LoginProvidersBlock providers={access.data.providers} callbackUrl={access.data.callbackUrl} />
          <LoginGroupsBlock access={access.data} />
          <DirectoryBlock access={access.data} />
          <CodeAppsBlock />
          <PeopleBlock access={access.data} />
          <ApiTokensBlock />
        </div>
      )}
    </SettingsSection>
  )
}

function LocalLogin({ access }: { access: Access }) {
  const queryClient = useQueryClient()
  const toggle = useMutation({
    mutationFn: (enabled: boolean) => api.setLocalLogin(enabled),
    onSuccess: () => queryClient.invalidateQueries({ queryKey: queryKeys.access }),
    onError: toastError("Não foi possível mudar o login com senha"),
  })
  return (
    <Field orientation="horizontal" className="max-w-[65ch]">
      <FieldContent>
        <FieldLabel htmlFor="access-local">E-mail e senha</FieldLabel>
        <FieldDescription>
          {access.localRequired
            ? "É o login da instalação e não pode ser desligado."
            : "Contas criadas aqui, em Pessoas. Desligado, elas ficam guardadas, mas ninguém entra com senha."}
        </FieldDescription>
      </FieldContent>
      <Switch
        id="access-local"
        checked={toggle.isPending ? toggle.variables : access.local}
        disabled={access.localRequired || toggle.isPending}
        onCheckedChange={(on) => toggle.mutate(on)}
      />
    </Field>
  )
}

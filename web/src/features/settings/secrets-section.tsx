import { useQuery, useQueryClient } from "@tanstack/react-query"

import { Skeleton } from "@/components/ui/skeleton"
import { NewVariableForm, VariableList, type VariableItem } from "@/features/variables/variables-editor"
import { api } from "@/lib/api"
import { queryKeys } from "@/lib/query-keys"
import { LoadError } from "./load-error"
import { SettingsSection } from "./settings-section"

/** Variáveis de ambiente da pessoa: as que valem em todos os repositórios e as de um só. */
export function SecretsSection({ initialName = "" }: { initialName?: string }) {
  const queryClient = useQueryClient()
  const list = useQuery({
    queryKey: queryKeys.secrets,
    queryFn: async (): Promise<VariableItem[]> => {
      const [everywhere, { items }] = await Promise.all([api.listSecrets(), api.listVariables()])
      return [...everywhere.map((name) => ({ id: "", name, repo: "" })), ...items].sort(
        (a, b) => a.name.localeCompare(b.name) || a.repo.localeCompare(b.repo)
      )
    },
  })
  const refresh = () =>
    Promise.all([
      queryClient.invalidateQueries({ queryKey: queryKeys.secrets }),
      queryClient.invalidateQueries({ queryKey: queryKeys.sandboxesVariables }),
    ])
  const save = (v: { name: string; value: string; repo: string }) =>
    (v.repo ? api.putVariable(v) : api.putSecret(v.name, v.value)).then(refresh)

  return (
    <SettingsSection
      id="secrets"
      title="Variáveis de ambiente"
      description="Tokens e configurações de que o agente precisa, só nas suas sandboxes. Ao salvar, as sessões novas abrem com elas, e o agente que pediu a variável é avisado. Os valores ficam no cofre e não são mostrados de novo aqui, mas o agente, e quem conduz uma sessão sua, consegue lê-los na sandbox."
    >
      {list.isPending && <Skeleton className="h-16 w-full max-w-2xl" />}
      {list.isError && <LoadError what="as variáveis" error={list.error} onRetry={() => void list.refetch()} />}
      {list.data?.length === 0 && <p className="text-sm text-muted-foreground">Nenhuma variável salva.</p>}
      {!!list.data?.length && (
        <VariableList
          label="Suas variáveis"
          items={list.data}
          onSave={save}
          onRemove={(v) => (v.id ? api.deleteVariable(v.id) : api.deleteSecret(v.name)).then(refresh)}
        />
      )}
      <NewVariableForm initialName={initialName} onSave={save} />
      <p className="max-w-[65ch] text-sm text-pretty text-muted-foreground">
        Com o mesmo nome, a de um repositório vence a que vale em todos, e a sua vence a do time. Para ver de onde veio
        cada uma, abra Variáveis no menu da sandbox.
      </p>
    </SettingsSection>
  )
}

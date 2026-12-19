import type { ReactNode } from "react"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { toast } from "sonner"

import { Skeleton } from "@/components/ui/skeleton"
import { api, type Blueprint } from "@/lib/api"
import { ConfirmDeleteButton } from "./confirm-delete-button"
import { LoadError } from "./load-error"
import { ProposalsBlock } from "./proposals-block"
import { SettingsGroupBlock, SettingsSection } from "./settings-section"

/** Blueprints salvos pela equipe e os do catálogo da empresa. */
export function BlueprintsSection() {
  const queryClient = useQueryClient()
  const list = useQuery({
    queryKey: ["blueprints"],
    queryFn: () => api.listBlueprints(),
  })
  const remove = useMutation({
    mutationFn: (id: string) => api.deleteBlueprint(id),
    onSuccess: () => queryClient.invalidateQueries({ queryKey: ["blueprints"] }),
    onError: (err) =>
      toast.error("Não foi possível apagar o blueprint", {
        description: err.message,
      }),
  })
  const all = list.data ?? []
  const catalog = all.filter((b) => b.source !== "snapshot")
  const saved = all.filter((b) => b.source === "snapshot")

  return (
    <SettingsSection
      title="Blueprints"
      description="Ponto de partida das sandboxes: o que já vem instalado e qual agente as sessões abrem."
    >
      <ProposalsBlock />
      {list.isPending && <Skeleton className="h-8 w-full" />}
      {list.isError && <LoadError what="os blueprints" error={list.error} onRetry={() => void list.refetch()} />}
      {list.isSuccess && (
        <>
          <SettingsGroupBlock title="Salvos pela equipe">
            {saved.length === 0 ? (
              <p className="max-w-[65ch] text-sm text-muted-foreground">
                Nenhum ainda. Peça ao agente, em qualquer sessão: “prepare este projeto e proponha um blueprint”. Se a sandbox já está
                pronta, use “Salvar como blueprint” no menu dela.
              </p>
            ) : (
              <BlueprintList
                items={saved}
                action={(b) => (
                  <ConfirmDeleteButton
                    label={`Apagar blueprint ${b.name}`}
                    title={`Apagar ${b.name}?`}
                    description="O blueprint deixa de existir para toda a equipe. As sandboxes em uso precisam ser apagadas antes."
                    confirmLabel="Apagar"
                    disabled={remove.isPending}
                    onConfirm={() => remove.mutate(b.id)}
                  />
                )}
              />
            )}
          </SettingsGroupBlock>
          <SettingsGroupBlock title="Catálogo da empresa">
            <BlueprintList items={catalog} />
            <p className="max-w-[65ch] text-xs text-muted-foreground">
              Definidos em YAML na configuração da plataforma, por quem a administra.
            </p>
          </SettingsGroupBlock>
        </>
      )}
    </SettingsSection>
  )
}

function BlueprintList({ items, action }: { items: Blueprint[]; action?: (b: Blueprint) => ReactNode }) {
  return (
    <ul className="flex flex-col divide-y divide-border border-y border-border">
      {items.map((b) => (
        <li key={b.id} className="flex min-h-11 items-center gap-3 py-2">
          <div className="flex min-w-0 flex-1 flex-col">
            <span className="truncate text-sm">{b.name}</span>
            {b.description && <span className="text-xs text-muted-foreground">{b.description}</span>}
          </div>
          {b.sessionInit && <span className="shrink-0 font-mono text-xs text-muted-foreground">{b.sessionInit}</span>}
          {action?.(b)}
        </li>
      ))}
    </ul>
  )
}

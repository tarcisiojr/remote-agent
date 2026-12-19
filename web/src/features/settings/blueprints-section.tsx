import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { toast } from "sonner"

import { Skeleton } from "@/components/ui/skeleton"
import { api } from "@/lib/api"
import { ConfirmDeleteButton } from "./confirm-delete-button"
import { LoadError } from "./load-error"
import { SettingsSection } from "./settings-section"

/** Blueprints criados a partir de sandboxes. */
export function BlueprintsSection() {
  const queryClient = useQueryClient()
  const list = useQuery({ queryKey: ["blueprints"], queryFn: () => api.listBlueprints() })
  const remove = useMutation({
    mutationFn: (id: string) => api.deleteBlueprint(id),
    onSuccess: () => queryClient.invalidateQueries({ queryKey: ["blueprints"] }),
    onError: (err) => toast.error("Não foi possível apagar o blueprint", { description: err.message }),
  })
  const saved = (list.data ?? []).filter((b) => b.source === "snapshot")

  return (
    <SettingsSection
      title="Blueprints salvos"
      description="Ambientes prontos, com repositório e dependências, compartilhados com a equipe."
    >
      {list.isPending && <Skeleton className="h-8 w-full max-w-xl" />}
      {list.isError && <LoadError what="os blueprints" error={list.error} onRetry={() => void list.refetch()} />}
      {list.isSuccess && saved.length === 0 && (
        <p className="max-w-2xl text-sm text-muted-foreground">
          Nenhum ainda. Prepare uma sandbox e use “Salvar como blueprint” no menu dela, na barra lateral.
        </p>
      )}
      {saved.length > 0 && (
        <ul className="flex max-w-xl flex-col divide-y divide-border border-y border-border">
          {saved.map((b) => (
            <li key={b.id} className="flex items-center gap-3 py-1.5">
              <div className="flex min-w-0 flex-col">
                <span className="truncate text-sm">{b.name}</span>
                {b.description && <span className="truncate text-xs text-muted-foreground">{b.description}</span>}
              </div>
              <ConfirmDeleteButton
                label={`Apagar blueprint ${b.name}`}
                title={`Apagar ${b.name}?`}
                description="O blueprint deixa de existir para toda a equipe. As sandboxes em uso precisam ser apagadas antes."
                confirmLabel="Apagar"
                disabled={remove.isPending}
                onConfirm={() => remove.mutate(b.id)}
              />
            </li>
          ))}
        </ul>
      )}
    </SettingsSection>
  )
}

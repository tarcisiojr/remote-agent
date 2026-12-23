import { useMutation, useQueryClient, type UseQueryResult } from "@tanstack/react-query"
import { CircleAlertIcon } from "lucide-react"
import { toast } from "sonner"

import { Button } from "@/components/ui/button"
import { Spinner } from "@/components/ui/spinner"
import { LoadError } from "@/features/settings/load-error"
import { api, type SandboxProfile } from "@/lib/api"
import { layersByLevel, levelLabel } from "@/lib/profiles"
import { queryKeys } from "@/lib/query-keys"
import { formatRelative } from "@/lib/session-status"
import { toastError } from "@/lib/toast-error"

/** O que a sandbox recebeu dos perfis e, se eles mudaram, o botão que aplica. */
export function SandboxProfileSummary({
  sandboxId,
  profile,
  now,
  onApplied,
}: {
  sandboxId: string
  profile: UseQueryResult<SandboxProfile, Error>
  now: Date
  /** O botão que aplica some: o foco precisa ir para outro lugar. */
  onApplied(): void
}) {
  const queryClient = useQueryClient()
  const apply = useMutation({
    mutationFn: () => api.applySandboxProfile(sandboxId),
    onSuccess: async (next) => {
      onApplied()
      queryClient.setQueryData(queryKeys.sandboxProfile(sandboxId), next)
      await queryClient.invalidateQueries({ queryKey: queryKeys.work(sandboxId) })
      toast.success("Perfil aplicado", { description: "Vale para as sessões que você abrir a partir de agora." })
    },
    onError: toastError("Não foi possível aplicar o perfil"),
  })
  if (profile.isError && !profile.data) {
    return <LoadError what="o perfil" error={profile.error} onRetry={() => void profile.refetch()} />
  }
  const data = profile.data
  // Quem não usa perfis não vê nada novo aqui.
  if (!data || (data.layers.length === 0 && !data.outdated && !data.error && !data.noMcp)) {
    return null
  }
  return (
    <section className="flex flex-col gap-2">
      <h2 className="text-sm font-medium">Perfil</h2>
      {data.layers.length > 0 ? (
        <ul className="flex flex-col gap-1 text-sm">
          {layersByLevel(data.layers).map(({ level, instructions, skills, mcpServers }) => (
            <li key={level} className="flex flex-wrap gap-x-1.5">
              <span className="text-muted-foreground">{levelLabel(level)}:</span>
              {instructions && <span>instruções{skills.length + mcpServers.length > 0 && ","}</span>}
              {skills.length > 0 && <span className="font-mono text-[0.8125rem] break-all">{skills.join(", ")}</span>}
              {mcpServers.length > 0 && (
                <span>
                  servidores MCP <span className="font-mono text-[0.8125rem] break-all">{mcpServers.join(", ")}</span>
                </span>
              )}
            </li>
          ))}
        </ul>
      ) : (
        <p className="text-sm text-muted-foreground">Esta sandbox está sem nada dos perfis.</p>
      )}
      {data.noMcp && (
        <p className="flex items-start gap-2 text-sm">
          <CircleAlertIcon aria-hidden className="mt-0.5 size-4 shrink-0 text-muted-foreground" />
          Os servidores MCP não chegam aqui: esta sandbox é de antes deles. Crie outra para usá-los.
        </p>
      )}
      {data.appliedAt && (
        <p className="text-xs text-muted-foreground">Aplicado {formatRelative(new Date(data.appliedAt), now)}.</p>
      )}
      {data.error && (
        <p role="alert" className="text-sm break-words">
          O último perfil não foi aplicado: {data.error}
        </p>
      )}
      {(data.outdated || data.error) && (
        <div className="flex flex-wrap items-center gap-x-3 gap-y-2">
          <Button
            variant="outline"
            size="sm"
            className="pointer-coarse:h-11"
            disabled={apply.isPending}
            onClick={() => apply.mutate()}
          >
            {apply.isPending && <Spinner data-icon="inline-start" />}
            {data.outdated ? "Aplicar perfil novo" : "Tentar de novo"}
          </Button>
          <span className="text-xs text-muted-foreground">As sessões abertas seguem com as instruções de antes.</span>
        </div>
      )}
    </section>
  )
}

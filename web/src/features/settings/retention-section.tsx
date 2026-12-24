import { useState } from "react"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { InfoIcon, TriangleAlertIcon } from "lucide-react"
import { toast } from "sonner"

import { Button } from "@/components/ui/button"
import { FieldGroup } from "@/components/ui/field"
import { Skeleton } from "@/components/ui/skeleton"
import { Spinner } from "@/components/ui/spinner"
import { StoredRecordings } from "@/features/recordings/stored-recordings"
import { api, type RetentionView } from "@/lib/api"
import { queryKeys } from "@/lib/query-keys"
import { AUDIT_DAYS, daysOptions, daysText, retentionTexts, sameDays, TASK_DAYS, USAGE_DAYS } from "@/lib/retention"
import { toastError } from "@/lib/toast-error"
import { ConfirmDialog } from "./confirm-delete-button"
import { DurationField } from "./duration-field"
import { LoadError } from "./load-error"
import { SettingsSection } from "./settings-section"

/** Por quanto tempo a plataforma guarda cada registro. */
export function RetentionSection({
  onOpenLimits,
  onOpenSecurity,
}: {
  onOpenLimits: () => void
  onOpenSecurity: () => void
}) {
  const query = useQuery({ queryKey: queryKeys.retention, queryFn: () => api.getRetention() })
  return (
    <SettingsSection
      id="retention"
      title="Retenção de dados"
      description="Por quanto tempo a plataforma guarda cada registro. O que passa do prazo é apagado aos poucos, uma vez por dia, e a auditoria diz quanto saiu."
    >
      {query.isPending && <Skeleton className="h-64 w-full max-w-xl" />}
      {query.isError && (
        <LoadError what="os prazos dos registros" error={query.error} onRetry={() => void query.refetch()} />
      )}
      {/* A chave recomeça o formulário quando os prazos salvos mudam, também por outra pessoa. */}
      {query.data && <RetentionForm key={query.data.retention.revision} {...query.data} />}
      <p className="max-w-xl text-sm text-pretty text-muted-foreground">
        Conversas e anexos ficam dentro da sandbox e são apagados com ela. O prazo deles está em{" "}
        <button
          type="button"
          className="rounded-sm text-foreground underline underline-offset-4 focus-visible:ring-3 focus-visible:ring-ring/50 focus-visible:outline-none pointer-coarse:py-2"
          onClick={onOpenLimits}
        >
          Tempos e limites
        </button>
        .
      </p>
      <StoredRecordings onOpenRules={onOpenSecurity} />
    </SettingsSection>
  )
}

function RetentionForm({ retention, defaults, ...min }: RetentionView) {
  const queryClient = useQueryClient()
  const [draft, setDraft] = useState(retention)
  const [confirming, setConfirming] = useState(false)
  const changed = !sameDays(draft, retention)
  const effect = useQuery({
    queryKey: queryKeys.retentionPreview(draft),
    queryFn: () => api.previewRetention(draft),
    enabled: changed,
    retry: false,
  })
  const save = useMutation({
    mutationFn: (confirm: boolean) => api.setRetention(draft, confirm),
    onSuccess: () => toast.success("Prazos salvos"),
    onError: toastError("Não foi possível salvar"),
    // Também na recusa: outra pessoa pode ter mudado os prazos agora.
    onSettled: () => queryClient.invalidateQueries({ queryKey: queryKeys.retention }),
  })
  const field = (key: "auditDays" | "taskDays" | "usageDays", presets: number[], shortest: number) => ({
    id: `retention-${key}`,
    options: daysOptions(presets, shortest, retention[key], defaults[key]),
    value: draft[key],
    onChange: (days: number) => setDraft((d) => ({ ...d, [key]: days })),
  })
  const gone = effect.data ? retentionTexts(effect.data) : []
  return (
    <form
      className="flex max-w-xl flex-col gap-6"
      onSubmit={(e) => {
        e.preventDefault()
        if (effect.data?.shortens) setConfirming(true)
        else save.mutate(false)
      }}
    >
      <FieldGroup>
        <DurationField label="Auditoria" {...field("auditDays", AUDIT_DAYS, min.auditMinDays)}>
          O que cada pessoa e cada agente fez, e os pedidos de rede já respondidos. O menor prazo é de{" "}
          {daysText(min.auditMinDays).toLowerCase()}, e só quem opera a instalação o muda. Para guardar por mais tempo
          em outro lugar, exporte ou envie por um webhook.
        </DurationField>
        <DurationField label="Tarefas e revisões encerradas" {...field("taskDays", TASK_DAYS, min.taskMinDays)}>
          Tarefas e revisões de código, a contar do último movimento. O que está em andamento, ou ainda tem sandbox,
          fica.
        </DurationField>
        <DurationField label="Registros de execução" {...field("usageDays", USAGE_DAYS, min.usageMinDays)}>
          Quando cada sandbox ficou ligada, e as sessões e tarefas que abriram. O painel de uso e o custo saem daqui.
        </DurationField>
      </FieldGroup>
      {changed && (
        <div
          role="status"
          aria-busy={effect.isFetching}
          className="flex min-h-5 gap-2 text-sm text-pretty text-muted-foreground"
        >
          {gone.length > 0 ? (
            <TriangleAlertIcon aria-hidden className="mt-0.5 size-4 shrink-0 text-destructive" />
          ) : (
            <InfoIcon aria-hidden className="mt-0.5 size-4 shrink-0" />
          )}
          {effect.isError ? (
            <p>Não foi possível calcular o que seria apagado. {effect.error.message}</p>
          ) : !effect.data ? (
            <p>Calculando o que seria apagado…</p>
          ) : gone.length === 0 ? (
            <p>Salvar não apaga nada agora.</p>
          ) : (
            <div className="flex flex-col gap-1 text-foreground">
              <p>Com estes prazos, a limpeza apaga, sem volta:</p>
              <ul className="list-disc pl-4 tabular-nums">
                {gone.map((text) => (
                  <li key={text}>{text}</li>
                ))}
              </ul>
            </div>
          )}
        </div>
      )}
      <div className="flex flex-wrap gap-2">
        <Button
          type="submit"
          size="sm"
          className="pointer-coarse:h-11"
          disabled={!changed || !effect.data || save.isPending}
        >
          {save.isPending && <Spinner data-icon="inline-start" />}
          Salvar
        </Button>
        {changed && (
          <Button
            type="button"
            variant="ghost"
            size="sm"
            className="pointer-coarse:h-11"
            onClick={() => setDraft(retention)}
          >
            Descartar mudanças
          </Button>
        )}
      </div>
      <ConfirmDialog
        open={confirming}
        onOpenChange={setConfirming}
        title="Guardar por menos tempo?"
        description={confirmText(gone)}
        confirmLabel={gone.length > 0 ? "Salvar e apagar" : "Salvar"}
        onConfirm={() => {
          setConfirming(false)
          save.mutate(true)
        }}
      />
    </form>
  )
}

function confirmText(gone: string[]): string {
  return gone.length > 0
    ? `A limpeza começa em minutos e apaga ${gone.join(", ")}. O que sai só volta de um backup.`
    : "Nada é apagado agora, mas daqui em diante os registros ficam guardados por menos tempo."
}

import { useState, type ReactNode } from "react"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { toast } from "sonner"

import { Button } from "@/components/ui/button"
import { Field, FieldDescription, FieldGroup, FieldLabel } from "@/components/ui/field"
import { Input } from "@/components/ui/input"
import { Select, SelectContent, SelectGroup, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select"
import { Skeleton } from "@/components/ui/skeleton"
import { Spinner } from "@/components/ui/spinner"
import { api, type Limits } from "@/lib/api"
import { DONE_KEEP_PRESETS, DONE_SUSPEND_PRESETS, durationOptions, IDLE_PRESETS } from "./limits"
import { LoadError } from "./load-error"
import { SettingsGroupBlock, SettingsSection } from "./settings-section"
import { queryKeys } from "@/lib/query-keys"
import { toastError } from "@/lib/toast-error"

/** Quando a plataforma suspende e apaga sandboxes, e quanto cada pessoa e tarefa pode usar. */
export function LimitsSection() {
  const query = useQuery({ queryKey: queryKeys.limits, queryFn: () => api.getLimits() })
  return (
    <SettingsSection
      id="limits"
      title="Tempos e limites"
      description="Quando suspender e apagar sandboxes, e quanto cada pessoa e tarefa pode usar. Vale para toda a plataforma, em até um minuto."
    >
      {query.isPending && <Skeleton className="h-64 w-full max-w-xl" />}
      {query.isError && (
        <LoadError what="os tempos e limites" error={query.error} onRetry={() => void query.refetch()} />
      )}
      {/* A chave recomeça o formulário quando os valores salvos mudam. */}
      {query.data && <LimitsForm key={JSON.stringify(query.data.limits)} {...query.data} />}
    </SettingsSection>
  )
}

function LimitsForm({ limits, defaults }: { limits: Limits; defaults: Limits }) {
  const queryClient = useQueryClient()
  const [draft, setDraft] = useState(limits)
  const set = (change: Partial<Limits>) => setDraft((d) => ({ ...d, ...change }))
  const changed = JSON.stringify(draft) !== JSON.stringify(limits)
  const isDefault = JSON.stringify(limits) === JSON.stringify(defaults)
  const save = useMutation({
    mutationFn: (next: Limits | null) => (next ? api.setLimits(next) : api.resetLimits()),
    onSuccess: async () => {
      await queryClient.invalidateQueries({ queryKey: queryKeys.limits })
      toast.success("Tempos e limites salvos")
    },
    onError: toastError("Não foi possível salvar"),
  })
  return (
    <form
      className="flex max-w-xl flex-col gap-8"
      onSubmit={(e) => {
        e.preventDefault()
        save.mutate(draft)
      }}
    >
      <SettingsGroupBlock title="Sandboxes">
        <FieldGroup>
          <DurationField
            id="limit-idle"
            label="Suspender quando ficar inativa"
            options={durationOptions(IDLE_PRESETS, limits.idleSuspend, defaults.idleSuspend, "Nunca suspender")}
            value={draft.idleSuspend}
            onChange={(idleSuspend) => set({ idleSuspend })}
          >
            Conta a partir do último terminal aberto e da última atividade do agente. Suspender libera memória e guarda
            os arquivos; ao retomar, a sessão volta com a mesma conversa.
          </DurationField>
          <CountField
            id="limit-sandboxes"
            label="Sandboxes por pessoa"
            max={50}
            value={draft.sandboxesPerUser}
            onChange={(sandboxesPerUser) => set({ sandboxesPerUser })}
          >
            Conta também as suspensas e as abertas por automação. Quem já passou do limite não perde nenhuma.
          </CountField>
        </FieldGroup>
      </SettingsGroupBlock>
      <SettingsGroupBlock title="Tarefas concluídas">
        <FieldGroup>
          <DurationField
            id="limit-done-suspend"
            label="Suspender a sandbox após"
            options={durationOptions(DONE_SUSPEND_PRESETS, limits.doneSuspend, defaults.doneSuspend)}
            value={draft.doneSuspend}
            onChange={(doneSuspend) => set({ doneSuspend })}
          >
            Tempo sem atividade depois que o MR ou PR é aceito. Um comentário na issue retoma a tarefa.
          </DurationField>
          <DurationField
            id="limit-done-keep"
            label="Apagar a sandbox após"
            options={durationOptions(DONE_KEEP_PRESETS, limits.doneKeep, defaults.doneKeep, "Nunca apagar")}
            value={draft.doneKeep}
            onChange={(doneKeep) => set({ doneKeep })}
          >
            Tempo suspensa sem ninguém retomar. Apaga os arquivos e a conversa; o que foi enviado ao repositório
            continua lá.
          </DurationField>
        </FieldGroup>
      </SettingsGroupBlock>
      <SettingsGroupBlock title="Automação">
        <FieldGroup>
          <CountField
            id="limit-notes"
            label="Comentários por hora, em cada tarefa"
            max={500}
            value={draft.notesPerHour}
            onChange={(notesPerHour) => set({ notesPerHour })}
          >
            Os que passarem do limite não chegam ao agente. Evita que duas automações conversem sem parar.
          </CountField>
          <CountField
            id="limit-events"
            label="Tarefas por hora, em cada gatilho de ferramenta"
            max={100}
            value={draft.eventsPerHour}
            onChange={(eventsPerHour) => set({ eventsPerHour })}
          >
            Vale para Grafana, Datadog e outras. Evita que uma enxurrada de alertas abra uma sandbox para cada um.
          </CountField>
        </FieldGroup>
      </SettingsGroupBlock>
      <div className="flex flex-wrap gap-2">
        <Button type="submit" size="sm" className="pointer-coarse:h-11" disabled={!changed || save.isPending}>
          {save.isPending && <Spinner data-icon="inline-start" />}
          Salvar
        </Button>
        {changed ? (
          <Button
            type="button"
            variant="ghost"
            size="sm"
            className="pointer-coarse:h-11"
            onClick={() => setDraft(limits)}
          >
            Descartar mudanças
          </Button>
        ) : (
          !isDefault && (
            <Button
              type="button"
              variant="ghost"
              size="sm"
              className="pointer-coarse:h-11"
              disabled={save.isPending}
              onClick={() => save.mutate(null)}
            >
              Voltar aos padrões
            </Button>
          )
        )}
      </div>
    </form>
  )
}

interface LimitFieldProps {
  id: string
  label: string
  value: number
  onChange: (value: number) => void
  /** O que muda na prática. */
  children: ReactNode
}

function DurationField({
  id,
  label,
  value,
  onChange,
  options,
  children,
}: LimitFieldProps & { options: { value: string; label: string }[] }) {
  return (
    <Field>
      <FieldLabel htmlFor={id}>{label}</FieldLabel>
      <Select items={options} value={String(value)} onValueChange={(v) => v && onChange(Number(v))}>
        <SelectTrigger id={id} className="w-full max-w-56 pointer-coarse:h-11">
          <SelectValue />
        </SelectTrigger>
        <SelectContent>
          <SelectGroup>
            {options.map((o) => (
              <SelectItem key={o.value} value={o.value}>
                {o.label}
              </SelectItem>
            ))}
          </SelectGroup>
        </SelectContent>
      </Select>
      <FieldDescription>{children}</FieldDescription>
    </Field>
  )
}

function CountField({ id, label, value, onChange, max, children }: LimitFieldProps & { max: number }) {
  return (
    <Field>
      <FieldLabel htmlFor={id}>{label}</FieldLabel>
      <Input
        id={id}
        type="number"
        inputMode="numeric"
        required
        min={1}
        max={max}
        className="max-w-28 tabular-nums pointer-coarse:h-11"
        value={value || ""}
        onChange={(e) => onChange(Math.trunc(Number(e.target.value)))}
      />
      <FieldDescription>{children}</FieldDescription>
    </Field>
  )
}

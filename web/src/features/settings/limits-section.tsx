import { useState } from "react"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { toast } from "sonner"

import { Button } from "@/components/ui/button"
import { FieldGroup } from "@/components/ui/field"
import { Skeleton } from "@/components/ui/skeleton"
import { Spinner } from "@/components/ui/spinner"
import { api, type Limits, type LimitsUsage } from "@/lib/api"
import { CountField } from "./count-field"
import { DurationField } from "./duration-field"
import {
  ACCESS_PRESETS,
  DONE_KEEP_PRESETS,
  DONE_SUSPEND_PRESETS,
  durationOptions,
  IDLE_PRESETS,
  KEEP_ON_PRESETS,
  KEEP_SUSPENDED_PRESETS,
  PRINT_PRESETS,
  usageText,
} from "./limits"
import { LimitsEffectNote } from "./limits-effect"
import { LoadError } from "./load-error"
import { SettingsGroupBlock, SettingsSection } from "./settings-section"
import { SizeCatalog } from "./size-catalog"
import { queryKeys } from "@/lib/query-keys"
import { toastError } from "@/lib/toast-error"
import { cn } from "@/lib/utils"

/** Quando a plataforma suspende e apaga sandboxes, e quanto cada pessoa e tarefa pode usar. */
export function LimitsSection() {
  const query = useQuery({ queryKey: queryKeys.limits, queryFn: () => api.getLimits() })
  return (
    <SettingsSection
      id="limits"
      title="Tempos e limites"
      description="Quando suspender e apagar sandboxes, e quanto cada pessoa e tarefa pode usar. Vale para toda a plataforma, em até um minuto; cada time pode encurtar os tempos."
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

function LimitsForm({ limits, defaults, usage }: { limits: Limits; defaults: Limits; usage: LimitsUsage }) {
  const queryClient = useQueryClient()
  const [draft, setDraft] = useState(limits)
  const set = (change: Partial<Limits>) => setDraft((d) => ({ ...d, ...change }))
  const changed = JSON.stringify(draft) !== JSON.stringify(limits)
  const isDefault = JSON.stringify(limits) === JSON.stringify(defaults)
  const save = useMutation({
    mutationFn: (next: Limits | null) => (next ? api.setLimits(next) : api.resetLimits()),
    onSuccess: async () => {
      await Promise.all([
        queryClient.invalidateQueries({ queryKey: queryKeys.limits }),
        queryClient.invalidateQueries({ queryKey: queryKeys.policy }),
      ])
      toast.success("Tempos e limites salvos")
    },
    onError: toastError("Não foi possível salvar"),
  })
  return (
    <form
      className={cn(
        "flex max-w-xl flex-col gap-8",
        // Quem navega por teclado não perde o campo atrás da barra de salvar.
        changed && "[&_button]:scroll-mb-36 [&_input]:scroll-mb-36"
      )}
      onSubmit={(e) => {
        e.preventDefault()
        save.mutate(draft)
      }}
    >
      <p className="text-sm text-pretty text-muted-foreground">{usageText(usage)}</p>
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
            os arquivos; ao retomar, a sessão volta com a mesma conversa. Um comando em andamento conta como atividade.
          </DurationField>
          <DurationField
            id="limit-keep-on"
            label="Manter ligada sem uso, no máximo"
            options={durationOptions(KEEP_ON_PRESETS, limits.keepOnMax, defaults.keepOnMax, "Não permitir", "first")}
            value={draft.keepOnMax}
            onChange={(keepOnMax) => set({ keepOnMax })}
          >
            Por quanto tempo o dono pode pedir que a sandbox não seja suspensa, a cada pedido.
          </DurationField>
          <DurationField
            id="limit-keep-suspended"
            label="Apagar a suspensa após"
            options={durationOptions(
              KEEP_SUSPENDED_PRESETS,
              limits.keepSuspended,
              defaults.keepSuspended,
              "Nunca apagar"
            )}
            value={draft.keepSuspended}
            onChange={(keepSuspended) => set({ keepSuspended })}
          >
            Tempo suspensa sem ninguém retomar. O dono é avisado pelo menos 7 dias antes, inclusive nas que já passaram
            do prazo hoje. A que tem trabalho não enviado ao repositório nunca é apagada por esta regra.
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
          <CountField
            id="limit-running"
            label="Ligadas ao mesmo tempo, por pessoa"
            max={50}
            min={0}
            value={draft.runningPerUser}
            onChange={(runningPerUser) => set({ runningPerUser })}
          >
            Com 0, não há limite. Além dele, a pessoa escolhe qual suspender, e a automação espera a vez.
          </CountField>
          <CountField
            id="limit-pinned"
            label="Fixadas por pessoa"
            max={50}
            min={0}
            value={draft.pinnedPerUser}
            onChange={(pinnedPerUser) => set({ pinnedPerUser })}
          >
            A sandbox fixada pelo dono nunca é apagada pela limpeza. Com 0, ninguém fixa, e as já fixadas voltam à
            regra.
          </CountField>
        </FieldGroup>
      </SettingsGroupBlock>
      <SizeCatalog sizes={draft.sizes} onChange={(sizes) => set({ sizes })} />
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
            continua lá. O dono é avisado 7 dias antes se sobrou trabalho sem enviar, ou se a tarefa foi concluída, ou
            este prazo encurtado, depois de ela parar.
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
      <SettingsGroupBlock title="Segurança">
        <FieldGroup>
          <DurationField
            id="limit-access"
            label="Validade do acesso da sandbox à plataforma"
            options={durationOptions(ACCESS_PRESETS, limits.agentTokenTTL, defaults.agentTokenTTL)}
            value={draft.agentTokenTTL}
            onChange={(agentTokenTTL) => set({ agentTokenTTL })}
          >
            A sandbox renova o acesso sozinha, sem interromper as sessões. Um tempo menor reduz por quanto tempo um
            token copiado serviria a outra pessoa. A mudança vale a partir da próxima renovação.
          </DurationField>
          <DurationField
            id="limit-prints"
            label="Guardar os prints do navegador por"
            options={durationOptions(PRINT_PRESETS, limits.printKeep, defaults.printKeep)}
            value={draft.printKeep}
            onChange={(printKeep) => set({ printKeep })}
          >
            São as imagens que o agente tira no navegador da sandbox. Só o dono as vê, e elas somem também com a
            sandbox.
          </DurationField>
        </FieldGroup>
      </SettingsGroupBlock>
      <div
        className={cn(
          "flex flex-col gap-3 bg-background",
          // Com mudanças, o efeito e o botão acompanham a rolagem.
          changed && "sticky bottom-0 z-10 -mx-1 border-t border-border px-1 py-3"
        )}
      >
        {changed && <LimitsEffectNote draft={draft} />}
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
      </div>
    </form>
  )
}

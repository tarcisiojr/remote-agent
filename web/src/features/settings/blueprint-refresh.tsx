import { useId, useState } from "react"
import { CirclePauseIcon } from "lucide-react"
import { toast } from "sonner"

import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert"
import { Button } from "@/components/ui/button"
import { Field, FieldDescription, FieldLabel } from "@/components/ui/field"
import { Spinner } from "@/components/ui/spinner"
import { Textarea } from "@/components/ui/textarea"
import type { BlueprintUpkeep } from "@/lib/api"
import { RecurrenceFields } from "./recurrence-fields"
import { describeCron, formatNextRun, FREQUENCIES, fromCron, toCron } from "./schedule"
import { PolicySwitch } from "./teams/policy-switch"
import { useSaveUpkeep } from "./use-upkeep"

/** A plataforma não refaz a mesma imagem mais de uma vez por dia. */
const REFRESH_FREQUENCIES = FREQUENCIES.filter((f) => f.value !== "hourly")

/** Quando a imagem é refeita sozinha, e por que parou. */
export function RefreshOptions({
  blueprintId,
  latestVersion,
  upkeep,
  onAssume,
}: {
  blueprintId: string
  /** A que está no editor, que pode não ser a em vigor. */
  latestVersion: number
  upkeep: BlueprintUpkeep
  /** Abre a escolha da conta de quem assume; ausente, se já está aberta. */
  onAssume?: () => void
}) {
  const save = useSaveUpkeep(blueprintId, upkeep)
  const { refresh, onFix, refreshable, responsible, editable, cron = "", timeZone = "", nextRunAt } = upkeep
  const lentByOther = !!responsible && !responsible.me
  const on = save.isPending ? (save.variables.refresh ?? refresh) : refresh
  // Desligar vale sempre; ligar é emprestar a própria conta.
  const locked = !refresh && (!refreshable || lentByOther)
  let help = "Refaz a imagem com os pacotes e correções mais recentes. Versões fixadas no Dockerfile não mudam."
  if (!refreshable) help = "Este blueprint usa uma imagem pronta. Não há o que refazer."
  else if (editable && locked) help += " Para ligar, assuma a manutenção com a sua conta."
  return (
    <div className="mt-2 flex flex-col gap-4">
      <PolicySwitch
        label="Atualizar automaticamente"
        help={help}
        checked={on}
        disabled={!editable || locked || save.isPending}
        onChange={(refresh) => save.mutate({ refresh })}
      />
      {editable && refreshable && !lentByOther && (
        <p className="max-w-[65ch] text-sm text-muted-foreground">
          As atualizações rodam com a sua conta e contam nos seus limites, mesmo quando outra pessoa edita este
          blueprint. Se outra pessoa mudar os arquivos, elas param até você confirmar.
        </p>
      )}
      {editable && !locked && !refresh && upkeep.inForce && upkeep.inForce.version !== latestVersion && (
        <div className="flex max-w-3xl flex-col gap-2 text-sm">
          <p>O editor mostra a versão {latestVersion}, que não vale. Ligar aceita estes arquivos:</p>
          <InForceFiles upkeep={upkeep} />
        </div>
      )}
      {refresh && (
        <>
          {upkeep.paused && <Paused blueprintId={blueprintId} upkeep={upkeep} onAssume={onAssume} />}
          {editable ? (
            <WhenForm key={`${cron} ${timeZone}`} blueprintId={blueprintId} upkeep={upkeep} />
          ) : (
            <p className="text-sm text-muted-foreground">
              {describeCron(cron)} ({timeZone}).
            </p>
          )}
          {nextRunAt && (
            <p className="max-w-[65ch] text-sm">
              A partir de: {formatNextRun(new Date(nextRunAt), new Date())}.{" "}
              <span className="text-muted-foreground">Uma manutenção roda por vez, então pode começar depois.</span>
            </p>
          )}
          <PolicySwitch
            label="Atualizar também quando surgir uma correção para uma falha de segurança"
            help="No máximo uma vez por semana, sem esperar a data."
            checked={save.isPending ? (save.variables.onFix ?? onFix) : onFix}
            disabled={!editable || save.isPending}
            onChange={(onFix) => save.mutate({ onFix })}
          />
        </>
      )}
    </div>
  )
}

function WhenForm({ blueprintId, upkeep }: { blueprintId: string; upkeep: BlueprintUpkeep }) {
  const id = useId()
  const save = useSaveUpkeep(blueprintId, upkeep)
  const before = upkeep.cron ?? ""
  const [recurrence, setRecurrence] = useState(() => fromCron(before))
  const cron = toCron(recurrence)
  const valid = !!cron && !!recurrence.time
  return (
    <form
      className="grid max-w-xl gap-4 sm:grid-cols-2"
      aria-label="Quando atualizar"
      onSubmit={(e) => {
        e.preventDefault()
        if (valid) save.mutate({ cron }, { onSuccess: () => toast.success("Horário salvo") })
      }}
    >
      <RecurrenceFields id={id} value={recurrence} frequencies={REFRESH_FREQUENCIES} onChange={setRecurrence} />
      <FieldDescription className="sm:col-span-2">
        {recurrence.frequency === "custom" &&
          "Minuto, hora, dia do mês, mês e dia da semana; no máximo uma vez por dia. "}
        No fuso {upkeep.timeZone}.
      </FieldDescription>
      {cron !== before && (
        <div className="flex flex-wrap gap-2 sm:col-span-2">
          <Button type="submit" size="sm" className="pointer-coarse:h-11" disabled={!valid || save.isPending}>
            {save.isPending && <Spinner data-icon="inline-start" />}
            Salvar horário
          </Button>
          <Button
            type="button"
            variant="ghost"
            size="sm"
            className="pointer-coarse:h-11"
            disabled={save.isPending}
            onClick={() => setRecurrence(fromCron(before))}
          >
            Cancelar
          </Button>
        </div>
      )}
    </form>
  )
}

/** Os arquivos que as atualizações rodam: o editor pode estar mostrando outros. */
export function InForceFiles({ upkeep: { inForce } }: { upkeep: BlueprintUpkeep }) {
  const id = useId()
  if (!inForce) return null
  const files = [
    ["devcontainer.json", inForce.devcontainer],
    ["Dockerfile", inForce.dockerfile],
  ]
  return (
    <div className="flex w-full min-w-0 flex-col gap-3 text-foreground">
      {files.map(([name, content]) => (
        <Field key={name} className="gap-1">
          <FieldLabel htmlFor={`${id}-${name}`}>
            <span>
              <span className="font-mono">{name}</span> em vigor, versão {inForce.version}
            </span>
          </FieldLabel>
          <Textarea
            id={`${id}-${name}`}
            value={content}
            readOnly
            className="max-h-64 min-h-0 font-mono text-xs leading-5"
          />
        </Field>
      ))}
    </div>
  )
}

/** Por que parou e o que a pessoa que está vendo pode fazer. */
function Paused({
  blueprintId,
  upkeep,
  onAssume,
}: {
  blueprintId: string
  upkeep: BlueprintUpkeep
  onAssume?: () => void
}) {
  const save = useSaveUpkeep(blueprintId, upkeep)
  const { reason, message } = upkeep.paused!
  const lentByOther = !!upkeep.responsible && !upkeep.responsible.me
  let next = "Confira as últimas rodadas antes de retomar."
  if (reason === "changed") {
    next = "Leia os arquivos em vigor antes de confirmar: eles vão rodar com a sua conta."
  }
  if (reason === "account") next = "Escolha outra conta de código para continuar."
  if (reason === "person") next = "Para continuar, alguém que edita o blueprint assume com a própria conta."
  return (
    <Alert className="max-w-3xl">
      <CirclePauseIcon aria-hidden />
      <AlertTitle>Pausada: {message}.</AlertTitle>
      <AlertDescription className="flex flex-col items-start gap-2">
        {upkeep.editable && <span>{next}</span>}
        {upkeep.editable && !lentByOther && reason === "changed" && <InForceFiles upkeep={upkeep} />}
        {upkeep.editable && lentByOther && onAssume && (
          <Button variant="outline" size="sm" className="text-foreground pointer-coarse:h-11" onClick={onAssume}>
            Assumir com a minha conta
          </Button>
        )}
        {upkeep.editable && !lentByOther && reason !== "account" && (
          <Button
            variant="outline"
            size="sm"
            className="text-foreground pointer-coarse:h-11"
            disabled={save.isPending}
            onClick={() =>
              save.mutate({ assume: true }, { onSuccess: () => toast.success("Atualização automática retomada") })
            }
          >
            {save.isPending && <Spinner data-icon="inline-start" />}
            {reason === "changed" ? "Confirmar e retomar" : "Retomar com a minha conta"}
          </Button>
        )}
      </AlertDescription>
    </Alert>
  )
}

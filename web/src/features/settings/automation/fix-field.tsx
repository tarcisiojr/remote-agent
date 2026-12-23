import { useState } from "react"
import { useMutation, useQueryClient } from "@tanstack/react-query"
import { CircleAlertIcon, CircleDashedIcon, ExternalLinkIcon, WrenchIcon } from "lucide-react"

import { OptionSelect } from "@/components/option-select"
import { Button } from "@/components/ui/button"
import { Field, FieldDescription, FieldLabel } from "@/components/ui/field"
import { Popover, PopoverContent, PopoverTrigger } from "@/components/ui/popover"
import { api, type TaskFix, type Trigger } from "@/lib/api"
import { allows } from "@/lib/permissions"
import { queryKeys } from "@/lib/query-keys"
import { toastError } from "@/lib/toast-error"
import { changeName, FIX_OPTIONS, fixChoice, fixOf, fixState, fixSummary, type FixChoice } from "./fix"
import { triggerTitle } from "./trigger-title"

/** Liga a correção do CI dos MRs e PRs que as tarefas abrem. */
export function FixField({
  id,
  className,
  github,
  value,
  onChange,
}: {
  id: string
  className?: string
  github: boolean
  value: FixChoice
  onChange: (value: FixChoice) => void
}) {
  return (
    <Field className={className}>
      <FieldLabel htmlFor={id}>Corrigir o CI</FieldLabel>
      <OptionSelect id={id} options={FIX_OPTIONS} value={value} onChange={(v) => onChange(v as FixChoice)} />
      <FieldDescription>
        {value === "off"
          ? "Se o CI de um MR ou PR da tarefa falhar, o agente só continua quando alguém comentar."
          : "Quando o CI do MR ou PR da tarefa falha, o agente recebe a falha e tenta corrigir. No limite, na mesma falha duas vezes seguidas ou se o pipeline mudar, ele para, e você recebe um aviso."}
      </FieldDescription>
      {value !== "off" && (
        <FieldDescription>
          Vale para os próximos MRs e PRs. No webhook, marque também{" "}
          <strong className="font-medium">{github ? "Workflow runs" : "Eventos de pipeline"}</strong>
          {github && ", e dê ao token a permissão Actions, de leitura"}. O log vai ao agente sem o que parece
          credencial, mas nenhum filtro acha todas: não deixe o CI imprimir segredos.
        </FieldDescription>
      )}
    </Field>
  )
}

/** Mostra se o gatilho corrige o CI, e deixa quem edita mudar. */
export function FixEditor({ trigger }: { trigger: Trigger }) {
  const queryClient = useQueryClient()
  const [open, setOpen] = useState(false)
  const [choice, setChoice] = useState<FixChoice>("off")
  const save = useMutation({
    mutationFn: () => {
      const fix = fixOf(choice)
      return api.updateTrigger(trigger.id, fix ? { fix } : { fixOff: true })
    },
    onSuccess: async () => {
      await queryClient.invalidateQueries({ queryKey: queryKeys.triggers })
      setOpen(false)
    },
    onError: toastError("Não foi possível mudar a correção do CI"),
  })
  const summary = fixSummary(trigger.fix)
  if (!allows(trigger, "trigger:edit")) {
    return <p className="truncate text-xs text-muted-foreground">{summary}</p>
  }
  return (
    <Popover
      open={open}
      onOpenChange={(next) => {
        if (next) setChoice(fixChoice(trigger.fix))
        setOpen(next)
      }}
    >
      <PopoverTrigger
        render={
          <Button
            variant="ghost"
            size="sm"
            className="-ml-2 flex max-w-full justify-start px-2 font-sans font-normal text-muted-foreground pointer-coarse:h-11"
            aria-label={`${summary}: correção do CI de ${triggerTitle(trigger)}`}
          >
            <WrenchIcon data-icon="inline-start" />
            <span className="truncate">{summary}</span>
          </Button>
        }
      />
      <PopoverContent
        aria-label="Correção do CI"
        align="start"
        className="max-h-[var(--available-height)] w-[28rem] max-w-[calc(100vw-2rem)] overflow-y-auto"
      >
        <form
          className="flex flex-col gap-4"
          onSubmit={(e) => {
            e.preventDefault()
            save.mutate()
          }}
        >
          <FixField
            id={`fix-${trigger.id}`}
            github={trigger.provider === "github"}
            value={choice}
            onChange={setChoice}
          />
          <Button type="submit" size="sm" className="self-start pointer-coarse:h-11" disabled={save.isPending}>
            Salvar
          </Button>
        </form>
      </PopoverContent>
    </Popover>
  )
}

const isWeb = (url?: string) => !!url && /^https?:\/\//.test(url)

function OutLink({ href, children }: { href: string; children: React.ReactNode }) {
  return (
    <a
      href={href}
      target="_blank"
      rel="noreferrer"
      className="inline-flex max-w-full min-w-0 items-center gap-1 underline-offset-2 hover:underline pointer-coarse:min-h-11"
    >
      <span className="min-w-0 text-pretty break-words">{children}</span>
      <ExternalLinkIcon aria-hidden className="size-3 shrink-0" />
    </a>
  )
}

/** O CI do MR ou PR da tarefa: a tentativa atual, por que parou e os jobs que falharam. */
export function ChangeChecks({ fix }: { fix: TaskFix }) {
  if (fix.state === "done") return null
  const stopped = fix.state === "stopped"
  const Icon = stopped ? CircleAlertIcon : CircleDashedIcon
  const name = changeName(fix)
  const line = `${name}: ${fixState(fix)}`
  const jobs = fix.jobs.filter((job) => isWeb(job.url))
  return (
    <div className="flex flex-col gap-0.5 pt-0.5 text-xs whitespace-normal text-muted-foreground">
      <div className="flex items-center gap-1.5">
        <Icon aria-hidden className={stopped ? "size-3.5 shrink-0 text-warning" : "size-3.5 shrink-0"} />
        {isWeb(fix.url) ? <OutLink href={fix.url!}>{line}</OutLink> : <span className="min-w-0">{line}</span>}
      </div>
      {fix.detail && <p className="ps-5 text-pretty first-letter:uppercase">{fix.detail}</p>}
      {jobs.length > 0 && (
        <ul aria-label={`Jobs que falharam no ${name}`} className="flex flex-wrap items-center gap-x-3 ps-5">
          <li aria-hidden>{jobs.length === 1 ? "Job que falhou:" : "Jobs que falharam:"}</li>
          {jobs.map((job) => (
            <li key={job.id} className="max-w-full min-w-0 font-mono">
              <OutLink href={job.url!}>{job.step ? `${job.name} / ${job.step}` : job.name}</OutLink>
            </li>
          ))}
        </ul>
      )}
    </div>
  )
}

import { useId, useState } from "react"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { CircleAlertIcon, CircleCheckIcon, KanbanIcon, TriangleAlertIcon } from "lucide-react"

import { OptionSelect } from "@/components/option-select"
import { Button } from "@/components/ui/button"
import { Checkbox } from "@/components/ui/checkbox"
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog"
import { Field, FieldContent, FieldDescription, FieldLabel } from "@/components/ui/field"
import { Skeleton } from "@/components/ui/skeleton"
import { Spinner } from "@/components/ui/spinner"
import { Switch } from "@/components/ui/switch"
import { useBoardMovers } from "@/features/teams/use-teams"
import { api, type BoardChoice, type FlowCheck, type FlowRequest, type FlowStage, type Trigger } from "@/lib/api"
import { allows } from "@/lib/permissions"
import { queryKeys } from "@/lib/query-keys"
import { toastError } from "@/lib/toast-error"
import { sourceName } from "@/lib/trigger-source"
import { LoadError } from "../load-error"
import { initialStages, STAGE_NAMES, stageHints } from "./flow"
import { triggerTitle } from "./trigger-title"

/** Nenhuma coluna: a etapa não move o cartão. */
const STAY = "stay"

/** O quadro que o gatilho acompanha, com o que o impede de andar; o dono o escolhe. */
export function FlowEditor({ trigger }: { trigger: Trigger }) {
  const [open, setOpen] = useState(false)
  const summary = trigger.flow ? `Acompanha o quadro ${trigger.flow.boardName}` : "Acompanhar pelo quadro"
  const mine = allows(trigger, "trigger:lend")
  if (!mine && !trigger.flow) return null
  return (
    <>
      {mine ? (
        <Button
          variant="ghost"
          size="sm"
          className="-ml-2 flex max-w-full justify-start px-2 font-normal text-muted-foreground pointer-coarse:h-11"
          aria-label={`${summary}: gatilho de ${triggerTitle(trigger)}`}
          onClick={() => setOpen(true)}
        >
          <KanbanIcon data-icon="inline-start" />
          <span className="truncate">{summary}</span>
        </Button>
      ) : (
        <p className="truncate text-xs text-muted-foreground">{summary}</p>
      )}
      {trigger.flowError && (
        <p className="flex items-start gap-1.5 text-xs whitespace-normal">
          <CircleAlertIcon aria-hidden className="mt-px size-3.5 shrink-0 text-warning" />
          <span className="min-w-0 break-words">O cartão não anda: {trigger.flowError}.</span>
        </p>
      )}
      <Dialog open={open} onOpenChange={setOpen}>
        <DialogContent className="sm:max-w-xl">
          <DialogHeader>
            <DialogTitle>Acompanhar pelo quadro</DialogTitle>
            <DialogDescription>
              Quem põe o cartão da issue na fila aciona o agente. Daí em diante a plataforma move o cartão, e a conversa
              segue pelos comentários.
            </DialogDescription>
          </DialogHeader>
          {/* Montado a cada abertura: começa sempre com o que está salvo. */}
          <FlowBody trigger={trigger} onDone={() => setOpen(false)} />
        </DialogContent>
      </Dialog>
    </>
  )
}

function FlowBody({ trigger, onDone }: { trigger: Trigger; onDone: () => void }) {
  const boards = useQuery({
    queryKey: queryKeys.triggerBoards(trigger.id),
    queryFn: () => api.listBoards(trigger.id),
    gcTime: 0,
    retry: false,
    refetchOnWindowFocus: false,
  })
  if (boards.isPending) {
    return <Skeleton aria-label="Lendo os quadros" className="h-64 w-full" />
  }
  if (boards.isError) {
    return (
      <>
        <LoadError what="os quadros" error={boards.error} onRetry={() => void boards.refetch()} />
        <StopFollowing trigger={trigger} onDone={onDone} />
      </>
    )
  }
  if (boards.data.length === 0) {
    return (
      <>
        <p className="text-muted-foreground">
          {trigger.provider === "github"
            ? "Nenhum projeto alcança este repositório. Crie um em Projects, no GitHub, com o campo Status, e abra esta tela de novo."
            : "Este projeto não tem quadros. Crie um em Planejar → Quadros de issues, no GitLab, e abra esta tela de novo. Os quadros de grupo não aparecem aqui."}
        </p>
        <StopFollowing trigger={trigger} onDone={onDone} />
      </>
    )
  }
  return <FlowForm trigger={trigger} boards={boards.data} onDone={onDone} />
}

/** Desliga o acompanhamento mesmo quando o servidor não mostra mais o quadro. */
function StopFollowing({ trigger, onDone }: { trigger: Trigger; onDone: () => void }) {
  const queryClient = useQueryClient()
  const stop = useMutation({
    mutationFn: () => api.clearFlow(trigger.id),
    onSuccess: async () => {
      await queryClient.invalidateQueries({ queryKey: queryKeys.triggers })
      onDone()
    },
    onError: toastError("Não foi possível deixar de acompanhar o quadro"),
  })
  if (!trigger.flow) return null
  return (
    <Button
      type="button"
      variant="ghost"
      className="self-start sm:mr-auto pointer-coarse:h-11"
      disabled={stop.isPending}
      onClick={() => stop.mutate()}
    >
      Deixar de acompanhar
    </Button>
  )
}

function FlowForm({ trigger, boards, onDone }: { trigger: Trigger; boards: BoardChoice[]; onDone: () => void }) {
  const id = useId()
  const queryClient = useQueryClient()
  const saved = boards.find((b) => b.id === trigger.flow?.boardId)
  const [board, setBoard] = useState<BoardChoice | undefined>(saved ?? (boards.length === 1 ? boards[0] : undefined))
  const [stages, setStages] = useState(() => (board ? initialStages(board, trigger.flow) : {}))
  const [anyMover, setAnyMover] = useState(!!trigger.flow?.anyMover)
  const [startQueued, setStartQueued] = useState(false)
  const moversAllowed = useBoardMovers(trigger.teamId ?? "")
  const request: FlowRequest = { boardId: board?.id ?? "", stages, anyMover }

  const check = useMutation({
    mutationFn: () => api.checkFlow(trigger.id, request),
    onError: toastError("Não foi possível conferir o quadro"),
  })
  const save = useMutation({
    mutationFn: () => api.setFlow(trigger.id, { ...request, startQueued }),
    onSuccess: async () => {
      await queryClient.invalidateQueries({ queryKey: queryKeys.triggers })
      onDone()
    },
    onError: toastError("Não foi possível acompanhar o quadro"),
  })
  /** O que foi conferido vale só para aquelas escolhas. */
  const changed = () => {
    check.reset()
    setStartQueued(false)
  }
  const pickBoard = (boardId: string) => {
    const next = boards.find((b) => b.id === boardId)
    if (!next) return
    setBoard(next)
    setStages(initialStages(next, trigger.flow))
    changed()
  }
  const pickColumn = (stage: FlowStage, column: string) => {
    setStages({ ...stages, [stage]: column === STAY ? "" : column })
    changed()
  }

  const ready = check.data?.problems.length === 0
  const pending = check.isPending || save.isPending
  return (
    <form
      className="flex min-w-0 flex-col gap-4"
      onSubmit={(e) => {
        e.preventDefault()
        if (pending || !stages.queue) return
        if (ready) save.mutate()
        else check.mutate()
      }}
    >
      <Field>
        <FieldLabel htmlFor={`${id}-board`}>Quadro</FieldLabel>
        <OptionSelect
          id={`${id}-board`}
          options={boards.map((b) => ({ value: b.id, label: b.name }))}
          value={board?.id ?? ""}
          placeholder="Escolha o quadro"
          disabled={pending}
          onChange={pickBoard}
        />
        {trigger.flow && !saved && (
          <FieldDescription>
            O quadro {trigger.flow.boardName}, salvo antes, não aparece mais no {sourceName(trigger.provider)}.
          </FieldDescription>
        )}
      </Field>
      {board && (
        <fieldset className="flex min-w-0 flex-col gap-3" disabled={pending}>
          <legend className="mb-2 text-sm font-medium">Coluna de cada etapa</legend>
          {stageHints(trigger.provider === "github" ? "PR" : "MR").map(({ stage, when }) => (
            <div
              key={stage}
              className="grid grid-cols-1 gap-1.5 sm:grid-cols-[minmax(0,1fr)_minmax(0,14rem)] sm:items-center sm:gap-4"
            >
              <div>
                <FieldLabel htmlFor={`${id}-${stage}`} className="font-normal">
                  {STAGE_NAMES[stage]}
                </FieldLabel>
                <p id={`${id}-${stage}-when`} className="text-xs text-muted-foreground">
                  {when}
                </p>
              </div>
              <OptionSelect
                id={`${id}-${stage}`}
                describedBy={`${id}-${stage}-when`}
                options={[
                  ...(stage === "queue" ? [] : [{ value: STAY, label: "Não mover" }]),
                  ...board.columns.map((c) => ({ value: c.id, label: c.name })),
                ]}
                value={stages[stage] || (stage === "queue" ? "" : STAY)}
                placeholder="Escolha a coluna"
                disabled={pending}
                onChange={(column) => pickColumn(stage, column)}
              />
            </div>
          ))}
        </fieldset>
      )}
      {board && (moversAllowed || anyMover) && (
        <Field orientation="horizontal">
          <FieldContent>
            <FieldLabel htmlFor={`${id}-movers`}>Quem move cartões também comanda o agente</FieldLabel>
            <FieldDescription>
              Desligado, só você e quem está em Quem aciona.{" "}
              {trigger.teamAccount
                ? `O agente age com @${trigger.teamAccount}, a conta do time, que nunca o comanda.`
                : "O agente age sempre com a sua conta."}
            </FieldDescription>
          </FieldContent>
          <Switch
            id={`${id}-movers`}
            checked={anyMover}
            disabled={pending}
            onCheckedChange={(on) => {
              setAnyMover(on)
              changed()
            }}
          />
        </Field>
      )}
      <div aria-live="polite">
        {check.data && (
          <CheckResult
            check={check.data}
            server={sourceName(trigger.provider)}
            queue={board?.columns.find((c) => c.id === stages.queue)?.name ?? ""}
            startQueued={startQueued}
            onStartQueued={setStartQueued}
          />
        )}
      </div>
      <DialogFooter>
        <StopFollowing trigger={trigger} onDone={onDone} />
        <Button type="submit" className="pointer-coarse:h-11" disabled={pending || !stages.queue}>
          {pending && <Spinner data-icon="inline-start" />}
          {ready ? "Acompanhar este quadro" : "Conferir"}
        </Button>
      </DialogFooter>
    </form>
  )
}

/** O que a conferência achou e o que vai acontecer ao ligar. */
function CheckResult({
  check,
  server,
  queue,
  startQueued,
  onStartQueued,
}: {
  check: FlowCheck
  server: string
  queue: string
  startQueued: boolean
  onStartQueued: (on: boolean) => void
}) {
  const id = useId()
  const cards = check.queued === 1 ? "1 cartão" : `${check.queued} cartões`
  return (
    <div className="flex flex-col gap-2 border-t border-border pt-3">
      {check.problems.map((text) => (
        <p key={text} className="flex items-start gap-2">
          <CircleAlertIcon aria-hidden className="mt-0.5 size-4 shrink-0 text-destructive" />
          <span className="min-w-0 break-words first-letter:uppercase">{text}</span>
        </p>
      ))}
      {check.warnings.map((text) => (
        <p key={text} className="flex items-start gap-2">
          <TriangleAlertIcon aria-hidden className="mt-0.5 size-4 shrink-0 text-warning" />
          <span className="min-w-0 break-words">{text}</span>
        </p>
      ))}
      {check.problems.length === 0 && (
        <>
          <p className="flex items-start gap-2">
            <CircleCheckIcon aria-hidden className="mt-0.5 size-4 shrink-0 text-success" />
            <span className="min-w-0">
              Pronto para ligar. Um cartão que entrar em {queue} começa uma tarefa
              {check.polled
                ? `, em até cerca de um minuto: o ${server} não avisa, e a plataforma consulta o quadro.`
                : "."}
            </span>
          </p>
          {check.queued > 0 && (
            <Field orientation="horizontal" className="pointer-coarse:min-h-11">
              <Checkbox id={id} checked={startQueued} onCheckedChange={(on) => onStartQueued(on === true)} />
              <FieldContent>
                <FieldLabel htmlFor={id} className="font-normal">
                  Começar também {check.queued === 1 ? "o" : "os"} {cards} que já{" "}
                  {check.queued === 1 ? "está" : "estão"} em {queue}
                </FieldLabel>
                <FieldDescription>
                  Sem marcar, {check.queued === 1 ? "ele fica como está" : "eles ficam como estão"}.
                </FieldDescription>
              </FieldContent>
            </Field>
          )}
        </>
      )}
    </div>
  )
}

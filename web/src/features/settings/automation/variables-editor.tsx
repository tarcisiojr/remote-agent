import { useState } from "react"
import { useMutation, useQueryClient } from "@tanstack/react-query"
import { TriangleAlertIcon, VariableIcon } from "lucide-react"

import { Button } from "@/components/ui/button"
import { Popover, PopoverContent, PopoverTrigger } from "@/components/ui/popover"
import { OwnVariablesField } from "@/features/variables/own-variables-field"
import { api, type Trigger } from "@/lib/api"
import { NO_VARIABLES, sameChoice, validChoice, variablesSummary } from "@/lib/own-variables"
import { allows } from "@/lib/permissions"
import { queryKeys } from "@/lib/query-keys"
import { toastError } from "@/lib/toast-error"
import { taskAgentOf, useTaskAgents } from "../task-agent-field"
import { triggerTitle } from "./trigger-title"

/** Mostra que variáveis do dono as tarefas recebem, e deixa só ele mudar. */
export function VariablesEditor({ trigger }: { trigger: Trigger }) {
  const queryClient = useQueryClient()
  const agents = useTaskAgents()
  const [open, setOpen] = useState(false)
  const saved = trigger.variables ?? NO_VARIABLES
  const [choice, setChoice] = useState(saved)
  const save = useMutation({
    mutationFn: () => api.updateTrigger(trigger.id, { variables: choice }),
    onSuccess: async () => {
      await Promise.all([
        queryClient.invalidateQueries({ queryKey: queryKeys.triggers }),
        queryClient.invalidateQueries({ queryKey: queryKeys.sandboxesVariables }),
      ])
      setOpen(false)
    },
    onError: toastError("Não foi possível mudar as variáveis das tarefas"),
  })
  const summary = variablesSummary(trigger)
  if (!allows(trigger, "trigger:variables")) {
    return <p className="truncate text-xs text-muted-foreground">{summary}</p>
  }
  const review = !!saved.unreviewed
  return (
    <Popover
      open={open}
      onOpenChange={(next) => {
        if (next) setChoice(saved)
        setOpen(next)
      }}
    >
      <PopoverTrigger
        render={
          <Button
            variant="ghost"
            size="sm"
            className="-ml-2 flex max-w-full justify-start px-2 font-sans font-normal text-muted-foreground pointer-coarse:h-11"
            aria-label={`${review ? `Revisar: ${summary.toLowerCase()}` : summary}, em ${triggerTitle(trigger)}`}
          >
            {review ? (
              <TriangleAlertIcon data-icon="inline-start" className="text-warning" />
            ) : (
              <VariableIcon data-icon="inline-start" />
            )}
            <span className="truncate">
              {/* A ação vem antes: a coluna é estreita e corta o fim. */}
              {review && <span className="text-foreground">Revisar: </span>}
              {review ? summary.toLowerCase() : summary}
            </span>
          </Button>
        }
      />
      <PopoverContent
        aria-label="Suas variáveis nas tarefas"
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
          <OwnVariablesField
            id={`variables-${trigger.id}`}
            teamId={trigger.teamId ?? ""}
            agent={taskAgentOf(trigger.agent, agents)}
            existing="trigger"
            value={choice}
            onChange={setChoice}
          />
          <Button
            type="submit"
            size="sm"
            className="self-start pointer-coarse:h-11"
            disabled={save.isPending || !validChoice(choice) || sameChoice(choice, saved)}
          >
            Salvar
          </Button>
        </form>
      </PopoverContent>
    </Popover>
  )
}

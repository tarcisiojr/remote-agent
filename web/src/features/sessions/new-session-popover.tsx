import { useState, type ReactElement } from "react"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"

import { Button } from "@/components/ui/button"
import { Field, FieldDescription, FieldError, FieldGroup, FieldLabel } from "@/components/ui/field"
import { Input } from "@/components/ui/input"
import { Popover, PopoverContent, PopoverTrigger } from "@/components/ui/popover"
import { Select, SelectContent, SelectGroup, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select"
import { Spinner } from "@/components/ui/spinner"
import { BriefField } from "@/features/handoff/brief-field"
import { useSandboxBrief } from "@/features/handoff/use-handoffs"
import { api, type Agent } from "@/lib/api"
import { agentLabel } from "@/lib/agent-label"
import { queryKeys } from "@/lib/query-keys"
import { toastError } from "@/lib/toast-error"

/** Sem escolha: o agente do blueprint, se homologado, ou o padrão da empresa. */
const ENVIRONMENT_AGENT = "ambiente"

const NAME_PATTERN = /^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$/

/** Valida o nome opcional da sessão; devolve a mensagem de erro ou null. */
export function validateSessionName(name: string): string | null {
  if (name === "" || NAME_PATTERN.test(name)) {
    return null
  }
  return "Use letras minúsculas, números e hífens (sem hífen no começo ou no fim)."
}

/**
 * Cria uma sessão numa sandbox. Inline num popover, sem modal: o nome é
 * opcional e Enter confirma. Com mais de um agente homologado, a pessoa
 * escolhe qual abrir.
 */
export function NewSessionPopover({
  sandboxId,
  first = false,
  trigger,
  onCreated,
}: {
  sandboxId: string
  /** A sandbox ainda não tem sessão. */
  first?: boolean
  trigger: ReactElement
  onCreated: (sandboxId: string, name: string) => void
}) {
  const [open, setOpen] = useState(false)
  const [name, setName] = useState("")
  const [agent, setAgent] = useState(ENVIRONMENT_AGENT)
  const queryClient = useQueryClient()
  const agents = useQuery({ queryKey: queryKeys.agents, queryFn: () => api.listAgents(), enabled: open })
  const choices = (agents.data ?? []).filter((a) => a.enabled)
  const brief = useSandboxBrief(sandboxId, open).data
  // Vazio, a pessoa não escolheu: só a primeira sessão começa com o resumo.
  const [withBrief, setWithBrief] = useState<boolean | null>(null)
  const acceptsBrief = choices.find((a) => a.id === agent)?.prompt !== "none"
  const usesBrief = !!brief && acceptsBrief && (withBrief ?? first)
  const validation = validateSessionName(name)

  const create = useMutation({
    mutationFn: () =>
      api.createSession(sandboxId, name || undefined, agent === ENVIRONMENT_AGENT ? undefined : agent, {
        withBrief: usesBrief,
      }),
    onSuccess: async (result) => {
      await queryClient.invalidateQueries({ queryKey: queryKeys.sandboxes })
      setOpen(false)
      setName("")
      setAgent(ENVIRONMENT_AGENT)
      setWithBrief(null)
      onCreated(sandboxId, result.name)
    },
    onError: toastError("Não foi possível criar a sessão"),
  })

  const submit = (event: { preventDefault(): void }) => {
    event.preventDefault()
    if (!validation) {
      create.mutate()
    }
  }

  const inputId = `new-session-${sandboxId}`
  return (
    <Popover open={open} onOpenChange={setOpen}>
      <PopoverTrigger render={trigger} />
      <PopoverContent aria-label="Nova sessão" align="start" className="w-72">
        <form onSubmit={submit}>
          <FieldGroup>
            <Field data-invalid={validation ? true : undefined}>
              <FieldLabel htmlFor={inputId}>Nova sessão em {sandboxId}</FieldLabel>
              <Input
                id={inputId}
                autoFocus
                placeholder="ex.: fix-auth"
                className="font-mono"
                value={name}
                onChange={(e) => setName(e.target.value.toLowerCase())}
                aria-invalid={validation ? true : undefined}
              />
              {validation ? (
                <FieldError>{validation}</FieldError>
              ) : (
                <FieldDescription>Opcional. Sem nome, a sandbox escolhe um.</FieldDescription>
              )}
            </Field>
            {choices.length > 1 && (
              <AgentField id={`${inputId}-agent`} agents={choices} value={agent} onChange={setAgent} />
            )}
            {brief && <BriefField brief={brief} accepts={acceptsBrief} checked={usesBrief} onChange={setWithBrief} />}
            <Button type="submit" size="sm" className="pointer-coarse:h-11" disabled={!!validation || create.isPending}>
              {create.isPending && <Spinner data-icon="inline-start" />}
              Criar sessão
            </Button>
          </FieldGroup>
        </form>
      </PopoverContent>
    </Popover>
  )
}

function AgentField({
  id,
  agents,
  value,
  onChange,
}: {
  id: string
  agents: Agent[]
  value: string
  onChange: (agent: string) => void
}) {
  const fallback = agents.find((a) => a.default)?.name
  const blocked = agents.find((a) => a.id === value)?.blocked
  const items = [
    { value: ENVIRONMENT_AGENT, label: "O do ambiente" },
    ...agents.map((a) => ({ value: a.id, label: agentLabel(a) })),
  ]
  return (
    <Field>
      <FieldLabel htmlFor={id}>Agente</FieldLabel>
      <Select items={items} value={value} onValueChange={(v) => v && onChange(v)}>
        <SelectTrigger id={id} className="w-full pointer-coarse:h-11">
          <SelectValue />
        </SelectTrigger>
        <SelectContent>
          <SelectGroup>
            {items.map((i) => (
              <SelectItem key={i.value} value={i.value}>
                {i.label}
              </SelectItem>
            ))}
          </SelectGroup>
        </SelectContent>
      </Select>
      {blocked && <FieldDescription>{blocked} Ele só abre nas sandboxes criadas antes disso.</FieldDescription>}
      {value === ENVIRONMENT_AGENT && (
        <FieldDescription>O do blueprint{fallback ? `; sem ele, ${fallback}` : ""}.</FieldDescription>
      )}
    </Field>
  )
}

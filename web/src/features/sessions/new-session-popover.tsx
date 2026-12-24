import { useRef, useState, type ReactElement } from "react"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"

import { Button } from "@/components/ui/button"
import { Field, FieldDescription, FieldError, FieldGroup, FieldLabel } from "@/components/ui/field"
import { Input } from "@/components/ui/input"
import { Popover, PopoverContent, PopoverTrigger } from "@/components/ui/popover"
import { Select, SelectContent, SelectGroup, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select"
import { Spinner } from "@/components/ui/spinner"
import { BriefField } from "@/features/handoff/brief-field"
import { useSandboxBrief } from "@/features/handoff/use-handoffs"
import { PlaybookPromptField } from "@/features/playbooks/playbook-prompt-field"
import { SavedPromptField } from "@/features/playbooks/saved-prompt-field"
import { usePlaybookPrompt, useSandboxPrompt } from "@/features/playbooks/use-playbooks"
import { useSuggestion } from "@/features/playbooks/use-suggestion"
import { api, type Agent } from "@/lib/api"
import { agentLabel } from "@/lib/agent-label"
import { queryKeys } from "@/lib/query-keys"
import { toastError } from "@/lib/toast-error"
import { cn } from "@/lib/utils"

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
  teamId = "",
  first = false,
  trigger,
  onCreated,
}: {
  sandboxId: string
  /** O time da sandbox: diz quais playbooks valem nela. */
  teamId?: string
  /** A sandbox ainda não tem sessão. */
  first?: boolean
  trigger: ReactElement
  onCreated: (sandboxId: string, name: string) => void
}) {
  const [open, setOpen] = useState(false)
  // Criada a sessão, o foco é do terminal dela: devolvê-lo ao botão levaria as teclas.
  const created = useRef(false)
  const [name, setName] = useState("")
  // Nulo, a pessoa não escolheu.
  const [picked, setPicked] = useState<string | null>(null)
  const queryClient = useQueryClient()
  const agents = useQuery({ queryKey: queryKeys.agents, queryFn: () => api.listAgents(), enabled: open })
  const choices = (agents.data ?? []).filter((a) => a.enabled)
  const brief = useSandboxBrief(sandboxId, open).data
  const saved = useSandboxPrompt(sandboxId, open).data
  const playbook = usePlaybookPrompt(teamId, open)
  // Vazio, a pessoa não escolheu: só a primeira sessão começa com o que já está pronto.
  const [start, setStart] = useState<"brief" | "saved" | "nothing" | null>(null)
  // Uma sessão começa com uma mensagem só; o playbook escolhido agora vale mais.
  const ready = first ? (brief ? "brief" : "saved") : "nothing"
  const offered = (id?: string) => choices.find((a) => a.id === id && !a.blocked)?.id
  // O pedido guardado traz o agente que o playbook dele sugeriu.
  const ofSaved = !playbook.chosen && (start ?? ready) === "saved" ? offered(saved?.agent) : undefined
  const agent = picked ?? ofSaved ?? ENVIRONMENT_AGENT
  const suggestAgent = useSuggestion(picked ?? ENVIRONMENT_AGENT, ENVIRONMENT_AGENT, (id) =>
    setPicked(id === ENVIRONMENT_AGENT ? null : id)
  )
  const acceptsBrief = choices.find((a) => a.id === agent)?.prompt !== "none"
  const startsWith = acceptsBrief && !playbook.chosen ? (start ?? ready) : "nothing"
  const usesBrief = !!brief && startsWith === "brief"
  const usesSaved = !!saved && startsWith === "saved"
  const validation = validateSessionName(name)

  const create = useMutation({
    mutationFn: () =>
      api.createSession(sandboxId, name || undefined, agent === ENVIRONMENT_AGENT ? undefined : agent, {
        ...(usesBrief && { withBrief: true }),
        ...(usesSaved && { withPrompt: true }),
        ...(acceptsBrief && playbook.request),
      }),
    onSuccess: async (result) => {
      await Promise.all([
        queryClient.invalidateQueries({ queryKey: queryKeys.sandboxes }),
        queryClient.invalidateQueries({ queryKey: queryKeys.sandboxPrompt(sandboxId) }),
      ])
      created.current = true
      setOpen(false)
      setName("")
      setPicked(null)
      setStart(null)
      playbook.reset()
      onCreated(sandboxId, result.name)
    },
    onError: toastError("Não foi possível criar a sessão"),
  })

  const submit = (event: { preventDefault(): void }) => {
    event.preventDefault()
    if (!validation && (playbook.ready || !acceptsBrief)) {
      create.mutate()
    }
  }

  const inputId = `new-session-${sandboxId}`
  return (
    <Popover
      open={open}
      onOpenChange={(next) => {
        created.current = false
        setOpen(next)
      }}
    >
      <PopoverTrigger render={trigger} />
      <PopoverContent
        aria-label="Nova sessão"
        align="start"
        finalFocus={() => !created.current}
        className={cn("max-w-[calc(100vw-1rem)]", playbook.chosen ? "w-[28rem]" : "w-72")}
      >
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
              <AgentField id={`${inputId}-agent`} agents={choices} value={agent} onChange={setPicked} />
            )}
            {brief && !playbook.chosen && (
              <BriefField
                brief={brief}
                accepts={acceptsBrief}
                checked={usesBrief}
                onChange={(on) => setStart(on ? "brief" : "nothing")}
              />
            )}
            {saved && !playbook.chosen && (
              <SavedPromptField
                text={saved.text}
                accepts={acceptsBrief}
                checked={usesSaved}
                onChange={(on) => setStart(on ? "saved" : "nothing")}
              />
            )}
            {acceptsBrief ? (
              <PlaybookPromptField prompt={playbook} onChosen={(p) => suggestAgent(offered(p?.agent))} />
            ) : (
              playbook.list.length > 0 && (
                <FieldDescription>
                  Este agente não recebe uma mensagem ao abrir, e por isso não usa playbooks.
                </FieldDescription>
              )
            )}
            <Button
              type="submit"
              size="sm"
              className="pointer-coarse:h-11"
              disabled={!!validation || (acceptsBrief && !playbook.ready) || create.isPending}
            >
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

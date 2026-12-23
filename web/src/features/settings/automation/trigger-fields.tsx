import { useState } from "react"
import { useMutation, useQueryClient } from "@tanstack/react-query"
import { PencilIcon } from "lucide-react"

import { Button } from "@/components/ui/button"
import { Field, FieldDescription, FieldLabel } from "@/components/ui/field"
import { Input } from "@/components/ui/input"
import { Popover, PopoverContent, PopoverTrigger } from "@/components/ui/popover"
import { Textarea } from "@/components/ui/textarea"
import { ToggleGroup, ToggleGroupItem } from "@/components/ui/toggle-group"
import { usePinnedSummary, useWork, WorkField } from "@/features/playbooks/work-field"
import { api, type Trigger } from "@/lib/api"
import { allows } from "@/lib/permissions"
import { incomplete, workOf, workRequest, type Work } from "@/lib/playbooks"
import { parseUsernames, SCM, type ScmProvider } from "@/lib/scm"
import { isTool, type ToolSource } from "@/lib/trigger-source"
import { PERMISSION_MODES } from "../permission-modes"
import { TaskAgentField, taskAgentName, usesPermissionMode, useTaskAgents } from "../task-agent-field"
import { CommandingNote, useCommanding, type Commanding } from "./commanding"
import { triggerTitle } from "./trigger-title"
import { queryKeys } from "@/lib/query-keys"
import { toastError } from "@/lib/toast-error"

export function InstructionsField({
  id,
  className,
  tool,
  value,
  onChange,
}: {
  id: string
  className?: string
  tool?: ToolSource
  value: string
  onChange: (value: string) => void
}) {
  return (
    <Field className={className}>
      <FieldLabel htmlFor={id}>Instruções para o agente</FieldLabel>
      <Textarea
        id={id}
        className="max-h-80 min-h-24"
        maxLength={3000}
        placeholder={
          tool
            ? "Ex.: descubra a causa e corrija se for no código. Não mexa em infraestrutura."
            : "Ex.: analise a causa e responda na descrição do PR. Não mexa em migrações."
        }
        value={value}
        onChange={(e) => onChange(e.target.value)}
      />
      <FieldDescription>
        {tool === "custom"
          ? "Obrigatórias: diga o que o agente faz com cada evento. Ele recebe o conteúdo inteiro do webhook."
          : tool
            ? "Valem mais que os passos padrão: investigar a causa, corrigir se for no código e resumir."
            : "O que fazer ao receber uma issue. Valem mais que o texto dela e que os passos padrão: criar o branch, implementar, testar e abrir o MR ou PR."}
      </FieldDescription>
    </Field>
  )
}

/** Mostra o começo das instruções e deixa o dono mudar sem refazer o webhook. */
export function InstructionsEditor({ trigger }: { trigger: Trigger }) {
  const queryClient = useQueryClient()
  const [open, setOpen] = useState(false)
  const [work, setWork] = useState<Work>({ instructions: "" })
  const pinned = trigger.playbook ? { choice: trigger.playbook, content: trigger.playbook.content } : undefined
  const { content } = useWork(work, pinned)
  const summary = usePinnedSummary(trigger.playbook, trigger.playbook?.content) || trigger.instructions
  const save = useMutation({
    mutationFn: () => api.updateTrigger(trigger.id, workRequest(work)),
    onSuccess: async () => {
      await queryClient.invalidateQueries({ queryKey: queryKeys.triggers })
      setOpen(false)
    },
    onError: toastError("Não foi possível salvar as instruções"),
  })
  if (!allows(trigger, "trigger:edit")) {
    return summary ? (
      <p className="truncate text-xs text-muted-foreground" title={trigger.instructions}>
        {summary}
      </p>
    ) : null
  }
  return (
    <Popover
      open={open}
      onOpenChange={(next) => {
        if (next) setWork(workOf(trigger))
        setOpen(next)
      }}
    >
      <PopoverTrigger
        render={
          <Button
            variant="ghost"
            size="sm"
            className="-ml-2 max-w-full justify-start px-2 font-sans font-normal text-muted-foreground pointer-coarse:h-11"
            aria-label={`Instruções do gatilho de ${triggerTitle(trigger)}`}
          >
            <PencilIcon data-icon="inline-start" />
            <span className="truncate">{summary || "Adicionar instruções"}</span>
          </Button>
        }
      />
      <PopoverContent aria-label="Instruções do gatilho" align="start" className="w-[28rem] max-w-[calc(100vw-2rem)]">
        <form
          className="flex flex-col gap-4"
          onSubmit={(e) => {
            e.preventDefault()
            save.mutate()
          }}
        >
          <WorkField
            id={`work-${trigger.id}`}
            work={work}
            onChange={setWork}
            pinned={pinned}
            teamId={trigger.teamId ?? ""}
            lends={allows(trigger, "trigger:lend")}
            fromEvent
          >
            <InstructionsField
              id={`instructions-${trigger.id}`}
              tool={isTool(trigger.provider) ? trigger.provider : undefined}
              value={work.instructions}
              onChange={(instructions) => setWork({ ...work, instructions })}
            />
          </WorkField>
          <Button
            type="submit"
            size="sm"
            className="self-start pointer-coarse:h-11"
            disabled={save.isPending || incomplete(work, content, trigger.provider === "custom")}
          >
            Salvar
          </Button>
        </form>
      </PopoverContent>
    </Popover>
  )
}

export function AllowedUsersField({
  id,
  className,
  provider,
  commanding,
  value,
  onChange,
}: {
  id: string
  className?: string
  provider: ScmProvider
  /** Quem comanda com a conta do time; nulo, o gatilho age com a do dono. */
  commanding: Commanding | null
  value: string
  onChange: (value: string) => void
}) {
  return (
    <Field className={className}>
      <FieldLabel htmlFor={id}>Quem mais pode acionar</FieldLabel>
      <Input
        id={id}
        className="font-mono"
        placeholder="ana, bruno"
        autoCapitalize="none"
        spellCheck={false}
        value={value}
        onChange={(e) => onChange(e.target.value)}
      />
      <FieldDescription>
        Usuários do {SCM[provider].name}, separados por vírgula.{" "}
        {commanding
          ? "Além deles, comandam as suas contas pessoais do servidor."
          : "O agente trabalha com a sua conta, mesmo quando outra pessoa aciona."}{" "}
        Issues, labels e comentários dos demais são ignorados, mesmo em repositório público.
      </FieldDescription>
      {commanding && <CommandingNote who={commanding} provider={provider} />}
    </Field>
  )
}

/** Quem aciona, em poucas palavras; com a conta do time, o dono vê os nomes. */
function whoTriggers({ teamAccount, commanders = [], allowedUsers, ignoredUsers = [], can }: Trigger): string {
  if (teamAccount && can.includes("trigger:lend")) {
    const [first, ...rest] = commanders
    if (!first) return "Ninguém"
    return rest.length === 0 ? `@${first}` : `@${first} e mais ${rest.length}`
  }
  const others = allowedUsers.length - ignoredUsers.length
  return others === 0 ? "Só o dono" : `Dono e mais ${others}`
}

/** Mostra quem aciona o gatilho e deixa o dono mudar sem refazer o webhook. */
export function AllowedUsersEditor({ trigger, provider }: { trigger: Trigger; provider: ScmProvider }) {
  const queryClient = useQueryClient()
  const [open, setOpen] = useState(false)
  const [text, setText] = useState("")
  const save = useMutation({
    mutationFn: () => api.updateTrigger(trigger.id, { allowedUsers: parseUsernames(text) }),
    onSuccess: async () => {
      await queryClient.invalidateQueries({ queryKey: queryKeys.triggers })
      setOpen(false)
    },
    onError: toastError("Não foi possível mudar quem aciona"),
  })
  const commanding = useCommanding(
    open && !!trigger.teamAccount,
    trigger.repoUrl,
    trigger.teamId ?? "",
    parseUsernames(text)
  )
  const summary = whoTriggers(trigger)
  if (!allows(trigger, "trigger:lend")) {
    return <span className="px-2.5 text-xs text-muted-foreground">{summary}</span>
  }
  return (
    <Popover
      open={open}
      onOpenChange={(next) => {
        if (next) setText(trigger.allowedUsers.join(", "))
        setOpen(next)
      }}
    >
      <PopoverTrigger
        render={
          <Button
            variant="ghost"
            size="sm"
            className="pointer-coarse:h-11"
            aria-label={`${summary}: mudar quem aciona ${trigger.repoUrl}`}
          >
            {summary}
          </Button>
        }
      />
      <PopoverContent aria-label="Quem pode acionar" align="start" className="w-80">
        <form
          className="flex flex-col gap-4"
          onSubmit={(e) => {
            e.preventDefault()
            save.mutate()
          }}
        >
          <AllowedUsersField
            id={`users-${trigger.id}`}
            provider={provider}
            commanding={commanding}
            value={text}
            onChange={setText}
          />
          <Button
            type="submit"
            size="sm"
            className="self-start pointer-coarse:h-11"
            disabled={save.isPending || !!commanding?.nobody}
          >
            Salvar
          </Button>
        </form>
      </PopoverContent>
    </Popover>
  )
}

/** Mostra o agente das tarefas e deixa o dono trocar sem refazer o webhook. */
export function TaskAgentEditor({ trigger }: { trigger: Trigger }) {
  const queryClient = useQueryClient()
  const agents = useTaskAgents()
  const [open, setOpen] = useState(false)
  const [agent, setAgent] = useState("")
  const [warm, setWarm] = useState(0)
  const save = useMutation({
    mutationFn: () => api.updateTrigger(trigger.id, { agent, warm }),
    onSuccess: async () => {
      await queryClient.invalidateQueries({ queryKey: queryKeys.triggers })
      setOpen(false)
    },
    onError: toastError("Não foi possível trocar o agente"),
  })
  const name = taskAgentName(trigger.agent, agents)
  const mode = PERMISSION_MODES.find((m) => m.value === trigger.permissionMode)?.short ?? trigger.permissionMode
  const agentSummary = usesPermissionMode(trigger.agent ?? "", agents) ? `${name} · ${mode}` : name
  const summary = trigger.warm > 0 ? `${agentSummary} · ${trigger.warm} de reserva` : agentSummary
  if (!allows(trigger, "trigger:edit")) {
    return <span className="px-2.5 text-xs text-muted-foreground">{summary}</span>
  }
  return (
    <Popover
      open={open}
      onOpenChange={(next) => {
        if (next) {
          setAgent(trigger.agent ?? "")
          setWarm(trigger.warm ?? 0)
        }
        setOpen(next)
      }}
    >
      <PopoverTrigger
        render={
          <Button
            variant="ghost"
            size="sm"
            className="pointer-coarse:h-11"
            aria-label={`${summary}: trocar o agente do gatilho de ${triggerTitle(trigger)}`}
          >
            {summary}
          </Button>
        }
      />
      <PopoverContent aria-label="Agente e reservas do gatilho" align="start" className="w-80">
        <form
          className="flex flex-col gap-4"
          onSubmit={(e) => {
            e.preventDefault()
            save.mutate()
          }}
        >
          <TaskAgentField id={`agent-${trigger.id}`} agents={agents} value={agent} onChange={setAgent} />
          <WarmField id={`warm-${trigger.id}`} value={warm} onChange={setWarm} />
          <Button type="submit" size="sm" className="self-start pointer-coarse:h-11" disabled={save.isPending}>
            Salvar
          </Button>
        </form>
      </PopoverContent>
    </Popover>
  )
}

/** Quantas sandboxes o gatilho deixa clonadas e preparadas, à espera de tarefa. */
function WarmField({ id, value, onChange }: { id: string; value: number; onChange: (n: number) => void }) {
  return (
    <Field>
      <FieldLabel id={id}>Sandboxes de reserva</FieldLabel>
      <ToggleGroup
        aria-labelledby={id}
        variant="outline"
        size="sm"
        className="self-start"
        value={[String(value)]}
        onValueChange={(next: string[]) => next[0] && onChange(Number(next[0]))}
      >
        {["0", "1", "2"].map((n) => (
          <ToggleGroupItem key={n} value={n} className="px-3 pointer-coarse:h-11">
            {n === "0" ? "Nenhuma" : n}
          </ToggleGroupItem>
        ))}
      </ToggleGroup>
      <FieldDescription>
        Ficam clonadas, preparadas e desligadas: a tarefa começa sem esperar o clone. Cada uma conta no seu limite de
        sandboxes.
      </FieldDescription>
    </Field>
  )
}

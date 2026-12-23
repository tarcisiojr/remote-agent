import { useQuery } from "@tanstack/react-query"

import { OptionSelect } from "@/components/option-select"
import { Field, FieldDescription, FieldLabel } from "@/components/ui/field"
import { api, type Agent } from "@/lib/api"
import { agentLabel } from "@/lib/agent-label"
import { queryKeys } from "@/lib/query-keys"

/** Sem escolha: o agente do blueprint, se homologado, ou o padrão da empresa. */
const ENVIRONMENT_AGENT = "ambiente"

/** O Claude Code e os launchers dele retomam a conversa e recebem o modo de permissão. */
export function claudeFamily(agent: Agent | undefined): boolean {
  return agent?.id === "claude" || (!!agent?.custom && agent.base === "claude")
}

/** Agentes que executam tarefas: homologados e capazes de receber a instrução. */
export function taskAgents(agents: Agent[]): Agent[] {
  return agents.filter((a) => a.enabled && !a.loginOf && (a.prompt !== "none" || claudeFamily(a)))
}

/** Os agentes que podem executar as tarefas de um gatilho ou agendamento. */
export function useTaskAgents(): Agent[] {
  const agents = useQuery({ queryKey: queryKeys.agents, queryFn: () => api.listAgents() })
  return taskAgents(agents.data ?? [])
}

/** O modo de permissão só vale para o Claude Code; "" é o do ambiente, em geral ele. */
export function usesPermissionMode(agentId: string, agents: Agent[]): boolean {
  return agentId === "" || claudeFamily(agents.find((a) => a.id === agentId))
}

/** O agente das tarefas; sem escolha, o padrão, que o blueprint pode trocar. */
export function taskAgentOf(agentId: string | undefined, agents: Agent[]): Agent | undefined {
  return agents.find((a) => (agentId ? a.id === agentId : a.default))
}

/** Nome do agente escolhido para as tarefas, para listas. */
export function taskAgentName(agentId: string | undefined, agents: Agent[]): string {
  if (!agentId) return "O do ambiente"
  return agents.find((a) => a.id === agentId)?.name ?? agentId
}

/**
 * Escolha do agente que executa as tarefas; value "" é o do ambiente.
 * `comments` explica o que acontece quando chega um comentário (gatilhos).
 */
export function TaskAgentField({
  id,
  className,
  agents,
  value,
  onChange,
  comments = true,
}: {
  id: string
  className?: string
  agents: Agent[]
  value: string
  onChange: (agent: string) => void
  comments?: boolean
}) {
  const fallback = agents.find((a) => a.default)?.name
  const chosen = agents.find((a) => a.id === value)
  const hint = !value
    ? `O do blueprint${fallback ? `; sem ele, ${fallback}` : ""}.`
    : !chosen
      ? "As próximas tarefas falham até você escolher um agente homologado."
      : chosen.blocked
        ? `${chosen.blocked} Até lá, as próximas tarefas falham.`
        : !comments
          ? null
          : claudeFamily(chosen)
            ? "Retoma a conversa da tarefa a cada comentário novo."
            : "Não retoma a conversa: a cada comentário novo, recomeça com o contexto da tarefa e o branch dela."
  const options = [
    { value: ENVIRONMENT_AGENT, label: "O do ambiente" },
    ...agents.map((a) => ({ value: a.id, label: agentLabel(a) })),
    // Um agente que saiu da homologação continua visível até a troca.
    ...(value && !chosen ? [{ value, label: `${value} (fora da homologação)` }] : []),
  ]
  return (
    <Field className={className}>
      <FieldLabel htmlFor={id}>Agente</FieldLabel>
      <OptionSelect
        id={id}
        options={options}
        value={value || ENVIRONMENT_AGENT}
        onChange={(v) => onChange(v === ENVIRONMENT_AGENT ? "" : v)}
      />
      {hint && <FieldDescription>{hint}</FieldDescription>}
    </Field>
  )
}

import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { toast } from "sonner"

import { Badge } from "@/components/ui/badge"
import { Button } from "@/components/ui/button"
import { Skeleton } from "@/components/ui/skeleton"
import { Switch } from "@/components/ui/switch"
import { api, type Agent, type AgentSettings } from "@/lib/api"
import { queryKeys } from "@/lib/query-keys"
import { toastError } from "@/lib/toast-error"
import { LoadError } from "./load-error"
import { SettingsSection } from "./settings-section"

/** Os agentes que as pessoas podem abrir nas sessões, e o padrão. */
export function AgentsSection() {
  const query = useQuery({ queryKey: queryKeys.agents, queryFn: () => api.listAgents() })
  return (
    <SettingsSection
      id="agents"
      title="Agentes homologados"
      description="Quais agentes as pessoas podem escolher ao abrir uma sessão. O blueprint define o ambiente; o agente vem daqui. Os destinos de cada um são liberados na rede enquanto ele estiver homologado."
    >
      {query.isPending && <Skeleton className="h-32 w-full max-w-xl" />}
      {query.isError && <LoadError what="os agentes" error={query.error} onRetry={() => void query.refetch()} />}
      {query.data && <AgentList agents={query.data} />}
    </SettingsSection>
  )
}

/** Configuração salva a partir da lista, com uma mudança aplicada. */
export function settingsWith(
  agents: Agent[],
  change: { enable?: string; disable?: string; default?: string }
): AgentSettings {
  const enabled = agents
    .filter((a) => (a.enabled || a.id === change.enable) && a.id !== change.disable)
    .map((a) => a.id)
  const current = agents.find((a) => a.default)?.id ?? enabled[0]
  return { enabled, default: change.default ?? current }
}

function AgentList({ agents }: { agents: Agent[] }) {
  const queryClient = useQueryClient()
  const save = useMutation({
    mutationFn: (next: AgentSettings) => api.setAgents(next),
    onSuccess: async () => {
      // Os destinos dos agentes mudam a lista da rede.
      await Promise.all([
        queryClient.invalidateQueries({ queryKey: queryKeys.agents }),
        queryClient.invalidateQueries({ queryKey: queryKeys.networkHosts }),
      ])
      toast.success("Agentes salvos")
    },
    onError: toastError("Não foi possível salvar"),
  })
  return (
    <ul className="flex max-w-xl flex-col divide-y divide-border border-y border-border">
      {agents.map((agent) => (
        <AgentRow
          key={agent.id}
          agent={agent}
          pending={save.isPending}
          onToggle={(on) => save.mutate(settingsWith(agents, on ? { enable: agent.id } : { disable: agent.id }))}
          onDefault={() => save.mutate(settingsWith(agents, { default: agent.id }))}
        />
      ))}
    </ul>
  )
}

function AgentRow({
  agent,
  pending,
  onToggle,
  onDefault,
}: {
  agent: Agent
  pending: boolean
  onToggle: (on: boolean) => void
  onDefault: () => void
}) {
  return (
    <li className="flex items-center gap-3 py-2.5">
      <div className="flex min-w-0 flex-col gap-0.5">
        <span className="flex items-center gap-2 text-sm font-medium">
          {agent.name}
          {agent.default && <Badge variant="secondary">padrão</Badge>}
        </span>
        <span className="text-xs text-pretty break-words text-muted-foreground">
          <span className="font-mono">{agent.command}</span> · {agent.hosts.join(", ")}
        </span>
      </div>
      <div className="ml-auto flex shrink-0 items-center gap-2">
        {agent.enabled && !agent.default && (
          <Button variant="ghost" size="sm" disabled={pending} onClick={onDefault}>
            Tornar padrão
          </Button>
        )}
        <Switch
          aria-label={`Homologar ${agent.name}`}
          title={agent.default ? "Torne outro agente o padrão antes de desligar este" : undefined}
          checked={agent.enabled}
          disabled={pending || agent.default}
          onCheckedChange={onToggle}
        />
      </div>
    </li>
  )
}

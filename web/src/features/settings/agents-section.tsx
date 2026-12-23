import { useState } from "react"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { PencilIcon, PlusIcon } from "lucide-react"
import { toast } from "sonner"

import { Badge } from "@/components/ui/badge"
import { Button } from "@/components/ui/button"
import { Skeleton } from "@/components/ui/skeleton"
import { Spinner } from "@/components/ui/spinner"
import { Switch } from "@/components/ui/switch"
import { api, type Agent, type AgentSettings } from "@/lib/api"
import { queryKeys } from "@/lib/query-keys"
import { toastError } from "@/lib/toast-error"
import { AgentEditor } from "./agent-editor"
import type { Draft } from "./agent-form"
import { ConfirmDialog } from "./confirm-delete-button"
import { agentCopy } from "./duplicate/drafts"
import { RowMenu } from "./duplicate/row-menu"
import { useDuplicate } from "./duplicate/use-duplicate"
import { LoadError } from "./load-error"
import { SettingsGroupBlock, SettingsSection } from "./settings-section"

const INSTALL_REFRESH_MS = 5_000

/** Os agentes que as pessoas podem abrir nas sessões, e o padrão. */
export function AgentsSection() {
  const query = useQuery({
    queryKey: queryKeys.agents,
    queryFn: () => api.listAgents(),
    // Acompanha a instalação até ela terminar.
    refetchInterval: (q) => (q.state.data?.some((a) => a.build === "building") ? INSTALL_REFRESH_MS : false),
  })
  // null: a lista; "new": cadastro; o id: edição de um cadastrado.
  const [editing, setEditing] = useState<string | null>(null)
  const copy = useDuplicate<{ from: string; draft: Draft }>()
  if (editing) {
    const agent = query.data?.find((a) => a.id === editing)
    return <AgentEditor key={editing} agent={agent} onClose={() => setEditing(null)} />
  }
  return (
    <>
      {copy.copying && <AgentEditor copy={copy.copying} onClose={copy.close} />}
      <div hidden={!!copy.copying}>
        <SettingsSection
          id="agents"
          title="Agentes homologados"
          description="Quais agentes as pessoas podem escolher ao abrir uma sessão. O blueprint define o ambiente; o agente vem daqui. Os destinos de cada um são liberados na rede enquanto ele estiver homologado."
        >
          {query.isPending && <Skeleton className="h-32 w-full max-w-xl" />}
          {query.isError && <LoadError what="os agentes" error={query.error} onRetry={() => void query.refetch()} />}
          {query.data && (
            <div className="max-w-xl">
              <SettingsGroupBlock
                title="Agentes"
                action={
                  <Button variant="outline" size="sm" className="pointer-coarse:h-11" onClick={() => setEditing("new")}>
                    <PlusIcon data-icon="inline-start" />
                    Cadastrar agente
                  </Button>
                }
              >
                <AgentList
                  agents={query.data}
                  onEdit={setEditing}
                  onDuplicate={(agent, from) =>
                    copy.start({ from: agent.name, draft: agentCopy(agent, query.data) }, from)
                  }
                />
              </SettingsGroupBlock>
            </div>
          )}
        </SettingsSection>
      </div>
    </>
  )
}

/** Configuração salva a partir da lista, com uma mudança aplicada. */
export function settingsWith(
  agents: Agent[],
  change: { enable?: string; disable?: string; default?: string }
): AgentSettings {
  const enabled = agents
    // A entrada de login acompanha o agente dela: não entra na lista salva.
    .filter((a) => !a.loginOf && (a.enabled || a.id === change.enable) && a.id !== change.disable)
    .map((a) => a.id)
  const current = agents.find((a) => a.default)?.id ?? enabled[0]
  return { enabled, default: change.default ?? current }
}

function AgentList({
  agents,
  onEdit,
  onDuplicate,
}: {
  agents: Agent[]
  onEdit: (id: string) => void
  onDuplicate: (agent: Agent, from: HTMLElement | null) => void
}) {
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
  const remove = useMutation({
    mutationFn: (id: string) => api.deleteAgent(id),
    onSuccess: async () => {
      await Promise.all([
        queryClient.invalidateQueries({ queryKey: queryKeys.agents }),
        queryClient.invalidateQueries({ queryKey: queryKeys.networkHosts }),
      ])
      toast.success("Agente apagado")
    },
    onError: toastError("Não foi possível apagar o agente"),
  })
  return (
    <ul className="flex flex-col divide-y divide-border border-y border-border">
      {agents
        .filter((agent) => !agent.loginOf)
        .map((agent) => (
          <AgentRow
            key={agent.id}
            agent={agent}
            pending={save.isPending || remove.isPending}
            onEdit={() => onEdit(agent.id)}
            onDuplicate={(from) => onDuplicate(agent, from)}
            onDelete={() => remove.mutate(agent.id)}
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
  onEdit,
  onDuplicate,
  onDelete,
}: {
  agent: Agent
  pending: boolean
  onToggle: (on: boolean) => void
  onDefault: () => void
  onEdit: () => void
  onDuplicate: (from: HTMLElement | null) => void
  onDelete: () => void
}) {
  const installing = agent.build === "building"
  return (
    <li className="flex flex-wrap items-center gap-x-3 gap-y-1.5 py-2.5">
      <div className="flex min-w-0 flex-1 basis-60 flex-col gap-0.5">
        <span className="flex flex-wrap items-center gap-x-2 gap-y-1 text-sm font-medium">
          {agent.name}
          {agent.default && <Badge variant="secondary">padrão</Badge>}
          {agent.custom && <Badge variant="outline">cadastrado</Badge>}
          <InstallBadge build={agent.build} />
          {agent.blocked && <Badge variant="destructive">impedido</Badge>}
        </span>
        <span className="text-xs text-pretty break-words text-muted-foreground">
          <span className="font-mono">{agent.command}</span>
          {agent.hosts.length > 0 && ` · ${agent.hosts.join(", ")}`}
          {agent.env.length > 0 && ` · precisa de ${agent.env.join(", ")}`}
        </span>
        {agent.blocked && (
          <span className="max-w-[65ch] text-xs text-pretty break-words">
            Fora das sandboxes novas. {agent.blocked}
          </span>
        )}
      </div>
      <div className="ml-auto flex shrink-0 items-center gap-1">
        {agent.enabled && !agent.default && (
          <Button variant="ghost" size="sm" disabled={pending} onClick={onDefault}>
            Tornar padrão
          </Button>
        )}
        {agent.custom && (
          <Button
            variant="ghost"
            size="icon-sm"
            className="pointer-coarse:size-11"
            aria-label={`Editar ${agent.name}`}
            title="Editar"
            disabled={pending}
            onClick={onEdit}
          >
            <PencilIcon />
          </Button>
        )}
        <RowMenu
          name={agent.name}
          removeDisabled={pending || agent.default}
          onDuplicate={onDuplicate}
          remove={
            agent.custom
              ? (open, setOpen) => (
                  <ConfirmDialog
                    open={open}
                    onOpenChange={setOpen}
                    title={`Apagar ${agent.name}?`}
                    description="Ele sai da lista e da Nova sessão. As sessões abertas com ele continuam até serem encerradas."
                    confirmLabel="Apagar"
                    onConfirm={onDelete}
                  />
                )
              : undefined
          }
        />
        <Switch
          aria-label={`Homologar ${agent.name}`}
          title={switchHint(agent)}
          checked={agent.enabled}
          disabled={pending || agent.default || (installing && !agent.enabled)}
          onCheckedChange={onToggle}
        />
      </div>
    </li>
  )
}

function switchHint(agent: Agent): string | undefined {
  if (agent.default) return "Torne outro agente o padrão antes de desligar este"
  if (agent.build === "building" && !agent.enabled) return "Homologue quando a instalação terminar"
  return undefined
}

/** O estado da instalação, quando ainda não está pronta. */
function InstallBadge({ build }: { build?: Agent["build"] }) {
  if (build === "building") {
    return (
      <Badge variant="outline">
        <Spinner data-icon="inline-start" />
        instalando
      </Badge>
    )
  }
  if (build === "failed") return <Badge variant="destructive">instalação falhou</Badge>
  return null
}

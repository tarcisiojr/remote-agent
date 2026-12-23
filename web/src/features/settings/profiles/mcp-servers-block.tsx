import { useRef, useState } from "react"
import { useMutation, useQuery } from "@tanstack/react-query"
import { ChevronRightIcon, CircleAlertIcon, CircleCheckIcon, CircleSlashIcon, PlusIcon } from "lucide-react"

import { Badge } from "@/components/ui/badge"
import { Button } from "@/components/ui/button"
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from "@/components/ui/collapsible"
import { Skeleton } from "@/components/ui/skeleton"
import { Spinner } from "@/components/ui/spinner"
import { api, type McpReport, type McpServer } from "@/lib/api"
import { mcpBlocked, mcpReason, mcpRequest, withoutMcp } from "@/lib/mcp-servers"
import { queryKeys } from "@/lib/query-keys"
import { toastError } from "@/lib/toast-error"
import { ConfirmDeleteButton } from "../confirm-delete-button"
import { LoadError } from "../load-error"
import { SettingsGroupBlock } from "../settings-section"
import { HelpSwitch } from "./help-switch"
import { McpServerForm } from "./mcp-server-form"
import { useRefreshProfiles } from "./use-refresh-profiles"

/** Os servidores MCP de um perfil: cadastrar, testar e escolher quem os recebe. */
export function McpServersBlock({ level }: { level: string }) {
  const list = useQuery({ queryKey: queryKeys.mcpServers(level), queryFn: () => api.listMcpServers(level) })
  const agents = useQuery({ queryKey: queryKeys.agents, queryFn: () => api.listAgents() })
  const [creating, setCreating] = useState(false)
  /** O que acabou de ser criado abre sozinho: o próximo passo é testar. */
  const [created, setCreated] = useState("")
  const add = useRef<HTMLButtonElement>(null)
  const { items = [], canEdit = false, canDelete = false, allowed = true, limit = 0 } = list.data ?? {}
  const full = items.length >= limit
  const outside = withoutMcp(agents.data ?? [])
  const close = () => {
    setCreating(false)
    add.current?.focus()
  }
  return (
    <SettingsGroupBlock
      title="Servidores MCP"
      action={
        canEdit &&
        allowed && (
          <Button
            ref={add}
            size="sm"
            className="pointer-coarse:h-11"
            disabled={full}
            aria-expanded={creating}
            onClick={() => setCreating(true)}
          >
            <PlusIcon data-icon="inline-start" />
            Novo servidor
          </Button>
        )
      }
    >
      <p className="max-w-[65ch] text-sm text-pretty text-muted-foreground">
        Dão ao agente ferramentas de fora, como a busca numa documentação. O pedido sai pela plataforma, que acrescenta
        a credencial sem entregá-la à sandbox. Servem os que atendem por HTTPS com uma credencial fixa; os que pedem o
        login de cada pessoa (OAuth), rodam por comando ou dependem de uma sessão contínua ainda não.
      </p>
      {outside.length > 0 && (
        <p className="flex max-w-[65ch] items-start gap-2 text-sm">
          <CircleAlertIcon aria-hidden className="mt-0.5 size-4 shrink-0 text-muted-foreground" />
          Não chegam a {new Intl.ListFormat("pt-BR").format(outside)}: a plataforma ainda não sabe configurá-los ali.
        </p>
      )}
      {!allowed && (
        <p className="max-w-[65ch] text-sm">
          A organização desligou os servidores pessoais: os seus ficam guardados, mas não chegam aos agentes.
        </p>
      )}
      {list.isPending && <Skeleton className="h-16 w-full" />}
      {list.isError && <LoadError what="os servidores MCP" error={list.error} onRetry={() => void list.refetch()} />}
      {canEdit && allowed && full && (
        <p className="text-sm text-muted-foreground">
          Este perfil chegou ao limite de {limit}. Apague um para cadastrar outro.
        </p>
      )}
      {creating && (
        <McpServerForm
          level={level}
          onCancel={close}
          onSaved={(server) => {
            setCreated(server.id)
            close()
          }}
        />
      )}
      {list.data && items.length === 0 && !creating && allowed && (
        <p className="text-sm text-muted-foreground">Nenhum servidor neste perfil.</p>
      )}
      {items.length > 0 && (
        <ul aria-label="Servidores MCP" className="flex flex-col divide-y divide-border border-y border-border">
          {items.map((s) => (
            <ServerRow
              key={s.id}
              level={level}
              server={s}
              canEdit={canEdit}
              canDelete={canDelete}
              initiallyOpen={s.id === created}
            />
          ))}
        </ul>
      )}
    </SettingsGroupBlock>
  )
}

interface ServerRowProps {
  level: string
  server: McpServer
  canEdit: boolean
  canDelete: boolean
}

function ServerRow({ initiallyOpen, ...row }: ServerRowProps & { initiallyOpen: boolean }) {
  const { server } = row
  // A linha pode aparecer antes de se saber que é a recém-criada: vale até a pessoa escolher.
  const [chosen, setOpen] = useState<boolean>()
  const open = chosen ?? initiallyOpen
  const changed = server.changed.length
  return (
    <li>
      <Collapsible open={open} onOpenChange={setOpen}>
        <CollapsibleTrigger className="group flex w-full items-start gap-2 rounded-md py-2 text-left outline-none hover:bg-muted/50 focus-visible:ring-3 focus-visible:ring-ring/50 pointer-coarse:min-h-11">
          <ChevronRightIcon
            aria-hidden
            className="mt-0.5 size-4 shrink-0 text-muted-foreground transition-transform group-data-panel-open:rotate-90 motion-reduce:transition-none"
          />
          <span className="flex min-w-0 flex-1 flex-col gap-0.5">
            <span className="flex flex-wrap items-center gap-x-2 gap-y-1">
              <span className="font-mono text-sm font-medium break-all">{server.name}</span>
              {!server.enabled && <Badge variant="secondary">desligado</Badge>}
              {server.enabled && server.blocked && (
                <Badge variant="secondary">
                  {server.blocked === "team" ? "não chega a todas as sandboxes" : "não chega aos agentes"}
                </Badge>
              )}
              {changed > 0 && (
                <Badge variant="outline">
                  {changed === 1 ? "1 ferramenta mudou" : `${changed} ferramentas mudaram`}
                </Badge>
              )}
            </span>
            <span className="line-clamp-2 text-sm break-words text-muted-foreground">{server.description}</span>
          </span>
        </CollapsibleTrigger>
        <CollapsibleContent>
          <ServerDetail {...row} />
        </CollapsibleContent>
      </Collapsible>
    </li>
  )
}

function ServerDetail({ level, server, canEdit, canDelete }: ServerRowProps) {
  const refresh = useRefreshProfiles()
  const [editing, setEditing] = useState(false)
  const [returned, setReturned] = useState(false)
  const set = useMutation({
    mutationFn: (to: Partial<Pick<McpServer, "enabled" | "unattended">>) =>
      api.updateMcpServer(server.id, { ...mcpRequest(server), ...to }),
    onSettled: refresh,
    onError: toastError("Não foi possível mudar o servidor"),
  })
  const remove = useMutation({
    mutationFn: () => api.deleteMcpServer(server.id),
    onSuccess: refresh,
    onError: toastError("Não foi possível apagar o servidor"),
  })
  const test = useMutation({
    mutationFn: () => api.testMcpServer(server.id),
    onSuccess: refresh,
    onError: toastError("Não foi possível testar o servidor"),
  })
  if (editing) {
    return (
      <div className="pt-1 pb-4 pl-6">
        <McpServerForm
          level={level}
          server={server}
          offered={test.data?.tools.map((t) => t.name)}
          onCancel={() => {
            setEditing(false)
            setReturned(true)
          }}
          onSaved={() => {
            setEditing(false)
            setReturned(true)
            test.reset()
          }}
        />
      </div>
    )
  }
  const erase = (
    <ConfirmDeleteButton
      label={`Apagar o servidor ${server.name}`}
      title={`Apagar o servidor ${server.name}?`}
      description={`A credencial vai junto, e os agentes deixam de alcançá-lo na hora.${canEdit ? " Para parar de usá-lo sem perder nada, desligue." : ""}`}
      confirmLabel="Apagar"
      disabled={remove.isPending}
      onConfirm={() => remove.mutate()}
    />
  )
  return (
    <div className="flex flex-col gap-3 pb-4 pl-6">
      <dl className="grid gap-x-4 gap-y-1 text-sm sm:grid-cols-[max-content_1fr]">
        <Fact label="Endereço">
          <span className="font-mono break-all">{server.url}</span>
        </Fact>
        <Fact label="Cabeçalhos">
          {server.headers.length > 0 ? (
            <span className="font-mono break-all">{server.headers.join(", ")}</span>
          ) : (
            "nenhum"
          )}
        </Fact>
        <Fact label="Ferramentas">
          {server.tools.length > 0 ? (
            <>
              só <span className="font-mono break-all">{server.tools.join(", ")}</span>
            </>
          ) : (
            "todas"
          )}
        </Fact>
        {server.savedBy && <Fact label="Salvo por">{server.savedBy}</Fact>}
      </dl>
      {server.blocked && (
        <p className="flex max-w-[65ch] items-start gap-2 text-sm">
          <CircleSlashIcon aria-hidden className="mt-0.5 size-4 shrink-0 text-muted-foreground" />
          {mcpBlocked(server.blocked)}
        </p>
      )}
      {server.changed.length > 0 && (
        <p className="flex max-w-[65ch] items-start gap-2 text-sm">
          <CircleAlertIcon aria-hidden className="mt-0.5 size-4 shrink-0 text-muted-foreground" />
          <span>
            Desde o último teste, o servidor mudou <span className="font-mono">{server.changed.join(", ")}</span>. Os
            agentes já recebem a versão nova.{canEdit && " Teste de novo e leia as descrições."}
          </span>
        </p>
      )}
      {!canEdit && canDelete && <div className="-ml-2">{erase}</div>}
      {canEdit && (
        <>
          <HelpSwitch
            id={`mcp-enabled-${server.id}`}
            label="Ligado"
            help="Desligar vale na hora, também para as sandboxes que já o receberam."
            checked={server.enabled}
            disabled={set.isPending}
            onChange={(enabled) => set.mutate({ enabled })}
          />
          <HelpSwitch
            id={`mcp-unattended-${server.id}`}
            label="Usar sem ninguém por perto"
            help="Vale nas tarefas que começam por issue, comentário ou agendamento. O que o servidor devolve é escrito por terceiros, e ali ninguém confere antes de o agente seguir."
            checked={server.unattended}
            disabled={set.isPending}
            onChange={(unattended) => set.mutate({ unattended })}
          />
          <div className="flex flex-wrap items-center gap-1">
            <Button
              variant="outline"
              size="sm"
              className="pointer-coarse:h-11"
              disabled={test.isPending}
              onClick={() => test.mutate()}
            >
              {test.isPending && <Spinner data-icon="inline-start" />}
              Testar
            </Button>
            <Button
              variant="outline"
              size="sm"
              autoFocus={returned}
              className="pointer-coarse:h-11"
              onClick={() => setEditing(true)}
            >
              Editar
            </Button>
            {erase}
          </div>
          <div aria-live="polite">{test.data && !test.isPending && <Report report={test.data} />}</div>
        </>
      )}
    </div>
  )
}

function Fact({ label, children }: { label: string; children: React.ReactNode }) {
  return (
    <div className="contents">
      <dt className="text-muted-foreground max-sm:mt-1">{label}</dt>
      <dd className="min-w-0">{children}</dd>
    </div>
  )
}

/** O que o servidor oferece, ou por que não respondeu. */
function Report({ report }: { report: McpReport }) {
  if (report.reason) {
    return (
      <p className="flex max-w-[65ch] items-start gap-2 text-sm">
        <CircleAlertIcon aria-hidden className="mt-0.5 size-4 shrink-0 text-destructive" />
        {mcpReason(report.reason)}
      </p>
    )
  }
  const n = report.tools.length
  return (
    <div className="flex flex-col gap-2">
      <p className="flex items-center gap-2 text-sm">
        <CircleCheckIcon aria-hidden className="size-4 shrink-0 text-muted-foreground" />
        {n === 0
          ? "O servidor respondeu, mas não oferece nenhuma ferramenta."
          : `O servidor respondeu com ${n === 1 ? "1 ferramenta" : `${n} ferramentas`}.`}
      </p>
      {n > 0 && (
        <ul
          aria-label="Ferramentas do servidor"
          tabIndex={0}
          className="flex max-h-80 flex-col gap-2 overflow-auto rounded-md bg-muted/50 px-3 py-2 outline-none focus-visible:ring-3 focus-visible:ring-ring/50"
        >
          {report.tools.map((t) => (
            <li key={t.name} className="flex flex-col gap-0.5 text-sm">
              <span className="flex flex-wrap items-center gap-x-2 gap-y-1">
                <span className="font-mono break-all">{t.name}</span>
                {!t.allowed && <Badge variant="secondary">não liberada</Badge>}
                {t.changed && <Badge variant="outline">nova ou mudou</Badge>}
              </span>
              <span className="max-w-[65ch] break-words text-muted-foreground">
                {t.description || "Sem descrição."}
              </span>
            </li>
          ))}
        </ul>
      )}
    </div>
  )
}

import { useState } from "react"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { PlusIcon } from "lucide-react"

import { Badge } from "@/components/ui/badge"
import { Button } from "@/components/ui/button"
import { Skeleton } from "@/components/ui/skeleton"
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table"
import { api, type Trigger } from "@/lib/api"
import { useOrigin } from "@/features/teams/use-teams"
import { allows } from "@/lib/permissions"
import { isTool, sourceName } from "@/lib/trigger-source"
import { formatRelative } from "@/lib/session-status"
import { ConfirmDeleteButton } from "../confirm-delete-button"
import { ListenEditor } from "../listen-field"
import { LoadError } from "../load-error"
import { SettingsGroupBlock } from "../settings-section"
import { Stopped } from "../stopped"
import { TriggerAccountEditor } from "./trigger-account"
import { InstructionsEditor, AllowedUsersEditor, TaskAgentEditor } from "./trigger-fields"
import { WebhookInstructions, WebhookPopover } from "./webhook-setup"
import { NewTriggerForm } from "./new-trigger-form"
import { triggerTitle } from "./trigger-title"
import { queryKeys } from "@/lib/query-keys"
import { toastError } from "@/lib/toast-error"

/** Lista de gatilhos; o formulário só aparece quando alguém vai criar um. */
export function Triggers() {
  const [creating, setCreating] = useState(false)
  const [created, setCreated] = useState<Trigger | null>(null)
  return (
    <SettingsGroupBlock
      title="Gatilhos"
      action={
        !creating &&
        !created && (
          <Button size="sm" className="pointer-coarse:h-11" onClick={() => setCreating(true)}>
            <PlusIcon data-icon="inline-start" />
            Novo gatilho
          </Button>
        )
      }
    >
      {creating && (
        <NewTriggerForm
          onCancel={() => setCreating(false)}
          onCreated={(t) => {
            setCreating(false)
            setCreated(t)
          }}
        />
      )}
      {created && <WebhookInstructions trigger={created} onDone={() => setCreated(null)} />}
      <TriggerList showEmpty={!creating && !created} />
    </SettingsGroupBlock>
  )
}

function TriggerList({ showEmpty }: { showEmpty: boolean }) {
  const queryClient = useQueryClient()
  const list = useQuery({
    queryKey: queryKeys.triggers,
    queryFn: () => api.listTriggers(),
    refetchInterval: 5000,
  })
  const now = new Date()
  const origin = useOrigin()
  const remove = useMutation({
    mutationFn: (id: string) => api.deleteTrigger(id),
    onSuccess: () => queryClient.invalidateQueries({ queryKey: queryKeys.triggers }),
    onError: toastError("Não foi possível remover o gatilho"),
  })
  if (list.isError) {
    return <LoadError what="os gatilhos" error={list.error} onRetry={() => void list.refetch()} />
  }
  if (list.isPending) {
    return <Skeleton className="h-8 w-full" />
  }
  if (list.data.length === 0) {
    return showEmpty ? (
      <p className="max-w-[65ch] text-sm text-muted-foreground">
        Nenhum gatilho. Crie um para cada repositório em que o agente deve atuar.
      </p>
    ) : null
  }
  return (
    <Table>
      <TableHeader>
        <TableRow>
          <TableHead>Origem</TableHead>
          <TableHead className="hidden sm:table-cell">Label</TableHead>
          <TableHead className="hidden lg:table-cell">Agente</TableHead>
          <TableHead className="hidden sm:table-cell">Quem aciona</TableHead>
          <TableHead>Webhook</TableHead>
          <TableHead className="w-10">
            <span className="sr-only">Ações</span>
          </TableHead>
        </TableRow>
      </TableHeader>
      <TableBody>
        {list.data.map((t) => (
          <TableRow key={t.id}>
            <TableCell className="w-full max-w-0">
              {isTool(t.provider) ? (
                <p className="truncate text-sm" title={t.repoUrl || undefined}>
                  {t.name} <span className="text-muted-foreground">· {sourceName(t.provider)}</span>
                </p>
              ) : (
                <p className="truncate font-mono text-xs" title={t.repoUrl}>
                  {triggerTitle(t)}
                </p>
              )}
              {origin(t) && (
                <p className="truncate text-xs text-muted-foreground first-letter:uppercase">{origin(t)}</p>
              )}
              <Stopped reason={t.blocked} />
              <InstructionsEditor trigger={t} />
              <div>
                <TriggerAccountEditor trigger={t} />
              </div>
              {!isTool(t.provider) && <ListenEditor trigger={t} title={triggerTitle(t)} />}
              {!isTool(t.provider) && (
                <div className="-ml-2 sm:hidden">
                  <AllowedUsersEditor trigger={t} provider={t.provider} />
                </div>
              )}
              <div className="-ml-2 lg:hidden">
                <TaskAgentEditor trigger={t} />
              </div>
              <p className="text-xs whitespace-normal text-muted-foreground">
                {t.lastEventAt
                  ? `Último evento ${formatRelative(new Date(t.lastEventAt), now)}: ${t.lastEvent}`
                  : "Nenhum evento recebido ainda"}
              </p>
            </TableCell>
            <TableCell className="hidden sm:table-cell">
              {t.label && <Badge variant="outline">{t.label}</Badge>}
            </TableCell>
            <TableCell className="hidden lg:table-cell">
              <TaskAgentEditor trigger={t} />
            </TableCell>
            <TableCell className="hidden sm:table-cell">
              {isTool(t.provider) ? (
                <span className="px-2.5 text-xs text-muted-foreground">Quem tem o token</span>
              ) : (
                <AllowedUsersEditor trigger={t} provider={t.provider} />
              )}
            </TableCell>
            <TableCell>
              {allows(t, "trigger:secret") ? (
                <WebhookPopover trigger={t} />
              ) : (
                <span className="px-2.5 text-xs text-muted-foreground">Só o dono</span>
              )}
            </TableCell>
            <TableCell>
              {allows(t, "trigger:delete") && (
                <ConfirmDeleteButton
                  label={`Remover gatilho de ${triggerTitle(t)}`}
                  title="Remover este gatilho?"
                  description="Novos eventos desta origem deixam de acionar o agente. Recriar o gatilho gera outra URL e outro token."
                  confirmLabel="Remover"
                  disabled={remove.isPending}
                  onConfirm={() => remove.mutate(t.id)}
                />
              )}
            </TableCell>
          </TableRow>
        ))}
      </TableBody>
    </Table>
  )
}

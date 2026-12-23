import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { ArchiveRestoreIcon, ClockIcon, ExternalLinkIcon, XIcon } from "lucide-react"

import { Button } from "@/components/ui/button"
import { api, type QueueItem } from "@/lib/api"
import { allows } from "@/lib/permissions"
import { queryKeys } from "@/lib/query-keys"
import { formatRelative } from "@/lib/session-status"
import { toastError } from "@/lib/toast-error"
import { cn } from "@/lib/utils"
import { ConfirmDeleteButton } from "../confirm-delete-button"
import { LoadError } from "../load-error"
import { SettingsGroupBlock } from "../settings-section"
import { lineName, queueDeadline, queueKind, queueLines, type QueueLine } from "./queue"

/** Muda a fila e relê o que a mostra, mesmo se falhar: a tarefa pode ter acabado de começar. */
function useQueueChange<T>(change: (id: string) => Promise<T>, failed: string) {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: change,
    onError: toastError(failed),
    onSettled: () =>
      Promise.all([
        queryClient.invalidateQueries({ queryKey: queryKeys.queue }),
        queryClient.invalidateQueries({ queryKey: queryKeys.tasks }),
      ]),
  })
}

/** Tudo o que espera para começar, por gatilho. Sem nada à espera, não aparece. */
export function QueueList() {
  const list = useQuery({ queryKey: queryKeys.queue, queryFn: () => api.listQueue(), refetchInterval: 5000 })
  if (list.isError && !list.data) {
    return (
      <SettingsGroupBlock title="Na fila">
        <LoadError what="a fila" error={list.error} onRetry={() => void list.refetch()} />
      </SettingsGroupBlock>
    )
  }
  if (!list.data?.length) return null
  return (
    <SettingsGroupBlock title="Na fila">
      <p className="max-w-[65ch] text-sm text-pretty text-muted-foreground">
        Começam sozinhas quando houver lugar. Em cada gatilho, a mais antiga vem antes; entre os gatilhos, a vaga
        alterna.
      </p>
      <div className="flex flex-col gap-5">
        {queueLines(list.data).map((line) => (
          <Line key={line.triggerId} line={line} />
        ))}
      </div>
    </SettingsGroupBlock>
  )
}

function Line({ line: { triggerId, name, items } }: { line: QueueLine }) {
  const cancel = useQueueChange((id) => api.cancelQueue(id), "Não foi possível tirar as tarefas da fila")
  const confirm = useQueueChange((id) => api.confirmQueue(id), "Não foi possível confirmar as tarefas")
  const count = (action: string) => items.filter((item) => allows(item, action)).length
  const cancelable = count("task:cancel")
  const restored = count("trigger:run")
  const title = lineName(name)
  return (
    <section aria-label={`Fila de ${title}`} className="flex flex-col">
      <div className="flex min-h-8 flex-wrap items-center justify-between gap-x-3">
        <h4 className="min-w-0 truncate text-xs font-medium" title={name}>
          <span className={title === name ? undefined : "font-mono"}>{title}</span>
          <span className="font-normal text-muted-foreground tabular-nums"> · {items.length}</span>
        </h4>
        <div className="-mr-2 flex items-center">
          {restored > 1 && (
            <Button
              variant="ghost"
              size="sm"
              className="pointer-coarse:h-11"
              disabled={confirm.isPending}
              onClick={() => confirm.mutate(triggerId)}
              aria-label={`Confirmar todas de ${title}`}
            >
              Confirmar todas
            </Button>
          )}
          {cancelable > 1 && (
            <ConfirmDeleteButton
              label={`Tirar todas de ${title} da fila`}
              text="Tirar todas"
              icon={null}
              className=""
              disabled={cancel.isPending}
              title={`Tirar as ${cancelable} tarefas da fila?`}
              description={leaving("Nenhuma delas começa.", items)}
              confirmLabel="Tirar todas"
              onConfirm={() => cancel.mutate(triggerId)}
            />
          )}
        </div>
      </div>
      <ul className="divide-y divide-border border-y border-border">
        {items.map((item) => (
          <Row key={item.id} item={item} />
        ))}
      </ul>
    </section>
  )
}

/** O que tirar da fila faz. A que voltou de um backup sai sem resposta na issue: ela já pode ter tido uma. */
const leaving = (none: string, items: QueueItem[]) =>
  items.some((item) => item.kind === "task" && item.number && item.reason !== "restored")
    ? `${none} A issue recebe uma resposta, e um comentário nela pede o trabalho de novo.`
    : none

function Row({ item }: { item: QueueItem }) {
  const cancel = useQueueChange((id) => api.cancelTask(id), "Não foi possível tirar a tarefa da fila")
  const confirm = useQueueChange((id) => api.confirmTask(id), "Não foi possível confirmar a tarefa")
  const restored = item.reason === "restored"
  const Icon = restored ? ArchiveRestoreIcon : ClockIcon
  const about = [
    formatRelative(new Date(item.since), new Date()),
    item.position && `${item.position}ª do gatilho`,
    queueDeadline(item),
  ].filter(Boolean)
  const name = `${queueKind(item)} ${item.title}`.trim()
  return (
    <li className="flex items-start gap-2 py-2">
      <Icon
        aria-hidden
        className={cn(
          "mt-0.5 size-4 shrink-0 pointer-coarse:mt-3.5",
          restored ? "text-warning" : "text-muted-foreground"
        )}
      />
      <div className="flex min-w-0 flex-1 flex-col gap-0.5">
        <Title item={item} />
        <p className="text-xs text-pretty text-muted-foreground first-letter:uppercase">{item.detail}</p>
        <p className="text-xs text-muted-foreground tabular-nums first-letter:uppercase">{about.join(" · ")}</p>
      </div>
      <div className="flex shrink-0 items-center gap-1">
        {restored && allows(item, "trigger:run") && (
          <Button
            variant="outline"
            size="sm"
            className="pointer-coarse:h-11"
            disabled={confirm.isPending}
            onClick={() => confirm.mutate(item.id)}
            aria-label={`Confirmar ${name}`}
          >
            Confirmar
          </Button>
        )}
        {allows(item, "task:cancel") && (
          <ConfirmDeleteButton
            label={`Tirar ${name} da fila`}
            icon={<XIcon />}
            className=""
            disabled={cancel.isPending}
            title="Tirar esta tarefa da fila?"
            description={leaving("Ela não começa.", [item])}
            confirmLabel="Tirar da fila"
            onConfirm={() => cancel.mutate(item.id)}
          />
        )}
      </div>
    </li>
  )
}

function Title({ item }: { item: QueueItem }) {
  const text = (
    <>
      <span className="shrink-0 font-mono text-xs text-muted-foreground">{queueKind(item)}</span>
      <span className="min-w-0 truncate">{item.title}</span>
    </>
  )
  if (!item.url) return <p className="flex items-center gap-1.5 text-sm pointer-coarse:min-h-11">{text}</p>
  return (
    <a
      href={item.url}
      target="_blank"
      rel="noreferrer"
      className="flex w-fit max-w-full items-center gap-1.5 text-sm hover:underline pointer-coarse:min-h-11"
    >
      {text}
      <ExternalLinkIcon aria-hidden className="size-3 shrink-0 text-muted-foreground" />
    </a>
  )
}

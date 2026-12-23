import { ExternalLinkIcon, KanbanIcon } from "lucide-react"

import { Badge } from "@/components/ui/badge"
import { Button } from "@/components/ui/button"
import { Skeleton } from "@/components/ui/skeleton"
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table"
import { allows } from "@/lib/permissions"
import { usePages } from "@/lib/use-pages"
import { api, type Task, type TaskBoard } from "@/lib/api"
import { formatRelative } from "@/lib/session-status"
import { ChangeChecks } from "./fix-field"
import { STAGE_NAMES } from "./flow"
import { LoadError } from "../load-error"
import { LoadMore } from "../load-more"
import { SettingsGroupBlock } from "../settings-section"
import { queryKeys } from "@/lib/query-keys"

const TASK_STATE: Record<Task["state"], { label: string; variant: "default" | "secondary" | "destructive" }> = {
  waiting: { label: "na fila", variant: "secondary" },
  starting: { label: "preparando", variant: "secondary" },
  running: { label: "trabalhando", variant: "default" },
  failed: { label: "falhou", variant: "destructive" },
  stopped: { label: "sandbox apagada", variant: "secondary" },
  canceled: { label: "cancelada", variant: "secondary" },
  done: { label: "concluída", variant: "secondary" },
}

/** Título da tarefa, com o link do evento quando ele tem um. */
function TaskTitle({ task }: { task: Task }) {
  const text = (
    <>
      <span className="shrink-0 font-mono text-xs text-muted-foreground">
        {task.issueIid ? `${task.project}#${task.issueIid}` : task.project}
      </span>
      <span className="truncate">{task.title}</span>
    </>
  )
  if (!task.issueUrl) {
    return <span className="flex items-center gap-1">{text}</span>
  }
  return (
    <a
      href={task.issueUrl}
      target="_blank"
      rel="noreferrer"
      className="flex items-center gap-1 truncate hover:underline pointer-coarse:min-h-11"
    >
      {text}
      <ExternalLinkIcon aria-hidden className="size-3 shrink-0 text-muted-foreground" />
    </a>
  )
}

/** Em que etapa do quadro a tarefa está. */
function BoardPlace({ board }: { board: TaskBoard }) {
  return (
    <a
      href={board.url}
      target="_blank"
      rel="noreferrer"
      className="flex w-fit max-w-full items-center gap-1.5 pt-0.5 text-xs text-muted-foreground hover:underline pointer-coarse:min-h-11"
    >
      <KanbanIcon aria-hidden className="size-3.5 shrink-0" />
      <span className="truncate">
        {board.paused ? "Cartão fora do fluxo" : STAGE_NAMES[board.stage]} no quadro {board.board}
      </span>
    </a>
  )
}

export function TaskList({ onOpenSession }: { onOpenSession: (sandboxId: string, session: string) => void }) {
  const list = usePages(queryKeys.tasks, (cursor) => api.listTasks(cursor), 5000)
  const now = new Date()
  return (
    <SettingsGroupBlock title="Tarefas">
      {list.isPending && <Skeleton className="h-8 w-full max-w-xl" />}
      {list.isError && !list.items && (
        <LoadError what="as tarefas" error={list.error} onRetry={() => void list.refetch()} />
      )}
      {list.items?.length === 0 && (
        <p className="max-w-[65ch] text-sm text-muted-foreground">
          Nenhuma tarefa ainda. Elas aparecem aqui quando um evento aciona um gatilho ou uma tarefa agendada é
          executada.
        </p>
      )}
      {!!list.items?.length && (
        <Table>
          <TableHeader>
            <TableRow>
              <TableHead>Evento</TableHead>
              <TableHead className="hidden sm:table-cell">Estado</TableHead>
              <TableHead className="hidden xl:table-cell">Branch</TableHead>
              <TableHead className="hidden sm:table-cell">Atualizada</TableHead>
              <TableHead className="sm:w-32">
                <span className="sr-only">Ações</span>
              </TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {list.items.map((t) => (
              <TableRow key={t.id}>
                <TableCell className="w-full max-w-0">
                  <TaskTitle task={t} />
                  <p className="flex items-center gap-2 pt-1 text-xs text-muted-foreground sm:hidden">
                    <Badge variant={TASK_STATE[t.state].variant}>{TASK_STATE[t.state].label}</Badge>
                    {formatRelative(new Date(t.updatedAt), now)}
                  </p>
                  {t.board && <BoardPlace board={t.board} />}
                  {t.fix && <ChangeChecks fix={t.fix} />}
                  {t.state === "failed" && t.detail && <p className="truncate text-xs text-destructive">{t.detail}</p>}
                  {(t.state === "waiting" || t.state === "canceled") && t.detail && (
                    <p className="text-xs text-pretty text-muted-foreground first-letter:uppercase">{t.detail}</p>
                  )}
                </TableCell>
                <TableCell className="hidden sm:table-cell">
                  <Badge variant={TASK_STATE[t.state].variant}>{TASK_STATE[t.state].label}</Badge>
                </TableCell>
                <TableCell className="hidden font-mono text-xs xl:table-cell">{t.branch}</TableCell>
                <TableCell className="hidden text-xs text-muted-foreground sm:table-cell">
                  {formatRelative(new Date(t.updatedAt), now)}
                </TableCell>
                <TableCell>
                  {t.session && t.state === "running" && allows(t, "task:follow") && (
                    <Button
                      variant="outline"
                      size="sm"
                      className="pointer-coarse:h-11"
                      onClick={() => onOpenSession(t.sandboxId, t.session)}
                    >
                      Acompanhar
                    </Button>
                  )}
                </TableCell>
              </TableRow>
            ))}
          </TableBody>
        </Table>
      )}
      <LoadMore list={list} label="Ver tarefas mais antigas" />
    </SettingsGroupBlock>
  )
}

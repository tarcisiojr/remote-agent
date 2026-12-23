import { useId, useState, type ReactNode } from "react"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { BanIcon, CircleCheckIcon, ClockIcon, OctagonXIcon, type LucideIcon } from "lucide-react"

import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert"
import { Button } from "@/components/ui/button"
import { Skeleton } from "@/components/ui/skeleton"
import { Spinner } from "@/components/ui/spinner"
import { api, type BlueprintDetail, type BlueprintRun } from "@/lib/api"
import { queryKeys } from "@/lib/query-keys"
import { formatRelative } from "@/lib/session-status"
import { toastError } from "@/lib/toast-error"
import { LoadError } from "./load-error"

const RUN_REFRESH_MS = 3000

export const activeRun = (runs?: BlueprintRun[]) => runs?.find((r) => !r.finishedAt)

/** As rodadas da manutenção, acompanhadas de perto só enquanto há uma em curso. */
export function useRuns(blueprintId: string) {
  return useQuery({
    queryKey: queryKeys.blueprintRuns(blueprintId),
    queryFn: () => api.listRuns(blueprintId),
    refetchInterval: (q) => (activeRun(q.state.data) ? RUN_REFRESH_MS : false),
  })
}

/** Começou sozinha, na data ou por uma correção. */
const isAutomatic = (run: BlueprintRun) => run.reason === "schedule" || run.reason === "fix"

export const versionName = (version: number) => (version ? `versão ${version}` : "versão original")
const stillValid = (current?: number) => `A ${versionName(current ?? 0)} continua valendo.`

/** Texto do servidor, com os comandos em mono. */
function Reason({ text }: { text: string }) {
  return text.split("`").map((part, i) =>
    i % 2 ? (
      <code key={i} className="break-words">
        {part}
      </code>
    ) : (
      part
    )
  )
}

/** A saída de um comando, com o fim à vista. */
export function RunOutput({ label, children }: { label: string; children: string }) {
  return (
    <pre
      tabIndex={0}
      aria-label={label}
      // Novas linhas entram embaixo: com a ordem invertida, a vista fica no fim.
      className="flex max-h-64 w-full flex-col-reverse overflow-auto rounded-md bg-terminal px-3 py-2 font-mono text-xs text-terminal-foreground"
    >
      <code className="break-words whitespace-pre-wrap">{children}</code>
    </pre>
  )
}

/** A saída de uma rodada, lida só ao abrir. */
function RunLog({ blueprintId, run }: { blueprintId: string; run: BlueprintRun }) {
  const detail = useQuery({
    queryKey: queryKeys.blueprintRun(blueprintId, run.id),
    queryFn: () => api.getRun(blueprintId, run.id),
  })
  if (detail.isPending) return <Skeleton className="h-16 w-full" />
  if (detail.isError) {
    return <LoadError what="a saída do teste" error={detail.error} onRetry={() => void detail.refetch()} />
  }
  return detail.data.log ? (
    <RunOutput label={`Saída do teste da ${versionName(run.version)}`}>{detail.data.log}</RunOutput>
  ) : (
    <p className="text-sm text-muted-foreground">Esta rodada não deixou saída.</p>
  )
}

function OutputButton({
  open,
  controls,
  label,
  onToggle,
}: {
  open: boolean
  controls: string
  label: string
  onToggle: () => void
}) {
  return (
    <Button
      variant="link"
      size="sm"
      className="px-0 pointer-coarse:h-11"
      aria-expanded={open}
      aria-controls={open ? controls : undefined}
      aria-label={`${open ? "Fechar" : "Ver"} a saída ${label}`}
      onClick={onToggle}
    >
      {open ? "Fechar a saída" : "Ver a saída"}
    </Button>
  )
}

export function CancelRun({ blueprintId, run }: { blueprintId: string; run: BlueprintRun }) {
  const queryClient = useQueryClient()
  const cancel = useMutation({
    mutationFn: () => api.cancelRun(blueprintId, run.id),
    onError: toastError("Não foi possível cancelar"),
    onSettled: () => queryClient.invalidateQueries({ queryKey: queryKeys.blueprints }),
  })
  return (
    <Button
      variant="outline"
      size="sm"
      className="pointer-coarse:h-11"
      aria-label={`Cancelar a rodada da ${versionName(run.version)}`}
      disabled={cancel.isPending}
      onClick={() => cancel.mutate()}
    >
      Cancelar
    </Button>
  )
}

/** O teste em curso, ou por que a última versão não passou nele. */
export function TrialStatus({ detail }: { detail: BlueprintDetail }) {
  const runs = useRuns(detail.id).data
  const outputId = useId()
  const [open, setOpen] = useState(false)
  const latest = detail.versions[0]
  const active = activeRun(runs)
  if (
    latest?.status === "testing" ||
    active?.state === "waiting" ||
    active?.state === "testing" ||
    active?.state === "saving"
  ) {
    const version = active?.version ?? latest.version
    return (
      <div className="flex flex-wrap items-center gap-x-3 gap-y-2">
        <p role="status" className="flex min-w-0 items-start gap-2 text-sm">
          {active?.state === "waiting" ? (
            <ClockIcon aria-hidden className="mt-0.5 size-4 shrink-0 text-muted-foreground" />
          ) : (
            <Spinner className="mt-0.5 shrink-0" />
          )}
          <span>
            {active?.state === "waiting"
              ? `O teste da ${versionName(version)} aguarda ${active.error || `uma vaga entre as sandboxes de quem ${isAutomatic(active) ? "empresta a conta" : "o pediu"}`}.`
              : active?.state === "saving"
                ? `A ${versionName(version)} passou no teste. Salvando o workspace.`
                : `Testando a ${versionName(version)}.`}{" "}
            {version !== (detail.version ?? 0) && stillValid(detail.version)}
          </span>
        </p>
        {active && detail.editable && <CancelRun blueprintId={detail.id} run={active} />}
      </div>
    )
  }
  if (active && active.kind !== "test") {
    return (
      <div className="flex flex-wrap items-center gap-x-3 gap-y-2">
        <p className="min-w-0 text-sm text-muted-foreground">
          Atualização com os mesmos arquivos. {stillValid(detail.version)}
          {detail.editable && " Salvar uma edição a cancela."}
        </p>
        {detail.editable && <CancelRun blueprintId={detail.id} run={active} />}
      </div>
    )
  }
  if (latest?.status !== "rejected") return null
  const run = runs?.find((r) => r.version === latest.version)
  const canceled = run?.state === "canceled"
  let why: ReactNode = "."
  if (run?.error && !canceled) {
    why = (
      <>
        : <Reason text={run.error} />.
      </>
    )
  }
  return (
    <div className="flex max-w-3xl flex-col gap-2">
      <Alert variant={canceled ? "default" : "destructive"}>
        {canceled ? <BanIcon aria-hidden /> : <OctagonXIcon aria-hidden />}
        <AlertTitle>
          {canceled
            ? `O teste da versão ${latest.version} foi cancelado`
            : `A versão ${latest.version} não passou no teste`}
          {why}
        </AlertTitle>
        <AlertDescription className="flex flex-col items-start gap-1">
          <span className="text-muted-foreground">{stillValid(detail.version)}</span>
          {run && !canceled && detail.editable && (
            <OutputButton
              open={open}
              controls={outputId}
              label={`do teste da versão ${latest.version}`}
              onToggle={() => setOpen(!open)}
            />
          )}
        </AlertDescription>
      </Alert>
      {open && run && (
        <div id={outputId}>
          <RunLog blueprintId={detail.id} run={run} />
        </div>
      )}
    </div>
  )
}

const RUN_ICON: Partial<Record<BlueprintRun["state"], LucideIcon>> = {
  done: CircleCheckIcon,
  failed: OctagonXIcon,
  canceled: BanIcon,
}

function runText(run: BlueprintRun): string {
  if (run.state === "done") {
    if (run.kind === "test") return "Passou no teste"
    if (run.kind === "workspace")
      return `Workspace atualizado${run.commit ? ` no commit \`${run.commit.slice(0, 8)}\`` : ""}`
    return run.reason === "fix" ? "Atualizado por uma correção de segurança" : "Atualizado"
  }
  const reason = run.error ?? ""
  if (run.state === "skipped") return `Não atualizado: ${reason}`
  if (run.state === "failed") return reason ? `Falhou: ${reason}` : "Falhou"
  return reason ? reason[0].toUpperCase() + reason.slice(1) : "Cancelada"
}

/** As rodadas que terminaram, da mais nova para a mais antiga. */
export function RunHistory({ detail, runs }: { detail: BlueprintDetail; runs: BlueprintRun[] }) {
  const id = useId()
  const [open, setOpen] = useState("")
  const ended = runs.filter((r) => r.finishedAt)
  const now = new Date()
  if (ended.length === 0) return null
  return (
    <div className="mt-3 flex flex-col gap-2">
      <h4 className="text-sm font-medium">Últimas rodadas</h4>
      <ul className="flex flex-col divide-y divide-border border-y border-border">
        {ended.map((run) => {
          const Icon = RUN_ICON[run.state] ?? ClockIcon
          const at = new Date(run.finishedAt!)
          return (
            <li key={run.id} className="flex min-h-11 flex-wrap items-center gap-x-3 gap-y-1 py-2 text-sm">
              <Icon
                aria-hidden
                className={`size-4 shrink-0 ${run.state === "failed" ? "text-destructive" : "text-muted-foreground"}`}
              />
              <span className="min-w-0">
                <Reason text={runText(run)} />
              </span>
              <span className="text-xs text-muted-foreground">
                {run.version ? `Versão ${run.version}` : "Versão original"},{" "}
                <time dateTime={run.finishedAt} title={at.toLocaleString("pt-BR")}>
                  {formatRelative(at, now)}
                </time>
              </span>
              {detail.editable && (run.state === "done" || run.state === "failed") && (
                <span className="ml-auto">
                  <OutputButton
                    open={open === run.id}
                    controls={id}
                    label={`da rodada da ${versionName(run.version)}, ${formatRelative(at, now)}`}
                    onToggle={() => setOpen(open === run.id ? "" : run.id)}
                  />
                </span>
              )}
              {open === run.id && (
                <div id={id} className="w-full">
                  <RunLog blueprintId={detail.id} run={run} />
                </div>
              )}
            </li>
          )
        })}
      </ul>
    </div>
  )
}

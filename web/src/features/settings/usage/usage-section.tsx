import { useId, useState } from "react"
import { keepPreviousData, useMutation, useQuery } from "@tanstack/react-query"
import { DownloadIcon, InfoIcon, TriangleAlertIcon } from "lucide-react"

import { OptionSelect } from "@/components/option-select"
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert"
import { Button } from "@/components/ui/button"
import { Field, FieldLabel } from "@/components/ui/field"
import { Skeleton } from "@/components/ui/skeleton"
import { useMe } from "@/features/auth/auth-gate"
import { api, ApiError, type UsageQuery, type UsageReport } from "@/lib/api"
import { allows } from "@/lib/permissions"
import { queryKeys } from "@/lib/query-keys"
import { toastError } from "@/lib/toast-error"
import {
  browserTimeZone,
  formatDayAndYear,
  formatHours,
  isUnused,
  measuredFrom,
  periodRange,
  timeZoneName,
  USAGE_PERIODS,
  type UsagePeriod,
} from "@/lib/usage"
import { cn } from "@/lib/utils"
import { LoadError } from "../load-error"
import { SettingsSection } from "../settings-section"
import { BudgetsBlock } from "./budgets-block"
import { TeamBudgetSummary } from "./team-budget"
import { UsageByDay } from "./usage-by-day"
import { UsageByTeam } from "./usage-by-team"
import { UsageSources, UsageSummary } from "./usage-summary"

const MINE = "me"
const ORGANIZATION = "organization"

const refused = (error: Error | null) => error instanceof ApiError && error.status >= 400 && error.status < 500

/** Quanto a pessoa, um time ou a organização usou a plataforma, sem dizer quem. */
export function UsageSection() {
  const me = useMe()
  const id = useId()
  const seesAll = allows(me, "usage:read")
  // A lista completa traz os times de que o administrador não participa.
  const list = useQuery({ queryKey: queryKeys.teams, queryFn: () => api.listTeams() })
  const teams = (list.data ?? me.teams).filter((t) => allows(t, "team:usage"))
  const [scope, setScope] = useState(seesAll ? ORGANIZATION : MINE)
  const [period, setPeriod] = useState<UsagePeriod>("30")
  const [lost, setLost] = useState(false)
  const now = new Date()
  const timeZone = browserTimeZone()
  const query: UsageQuery = {
    ...(scope === MINE || scope === ORGANIZATION ? { scope } : { scope: "team", teamId: scope }),
    ...periodRange(period, timeZone, now),
    timeZone,
  }
  const usage = useQuery({
    queryKey: queryKeys.usage(query),
    queryFn: () => api.getUsage(query),
    placeholderData: keepPreviousData,
    retry: (failures, error) => !refused(error) && failures < 2,
  })
  // A pessoa deixou de cuidar do time, ou ele foi apagado, com a tela aberta.
  if (query.scope === "team" && usage.error instanceof ApiError && usage.error.status === 404) {
    setScope(MINE)
    setLost(true)
  }
  const scopes = [
    { value: MINE, label: "Meu uso" },
    ...(seesAll ? [{ value: ORGANIZATION, label: "Organização" }] : []),
    ...teams.map((t) => ({ value: t.id, label: t.name, group: "Times" })),
  ]
  const report = usage.data

  return (
    <SettingsSection
      id="usage"
      title="Uso"
      description="Sessões, tarefas e tempo das sandboxes num período. Só aparecem totais, nunca de quem é o uso."
    >
      <div className="flex flex-wrap gap-4">
        {scopes.length > 1 && (
          <Field className="w-full sm:w-64">
            <FieldLabel htmlFor={`${id}-scope`}>Uso de</FieldLabel>
            <OptionSelect
              id={`${id}-scope`}
              options={scopes}
              value={scope}
              onChange={(value) => {
                setScope(value)
                setLost(false)
              }}
            />
          </Field>
        )}
        <Field className="w-full sm:w-48">
          <FieldLabel htmlFor={`${id}-period`}>Período</FieldLabel>
          <OptionSelect
            id={`${id}-period`}
            options={USAGE_PERIODS}
            value={period}
            onChange={(value) => setPeriod(value as UsagePeriod)}
          />
        </Field>
        <p className="w-full text-sm text-muted-foreground">
          De {formatDayAndYear(query.from)} a {formatDayAndYear(query.to)}. Os dias seguem o fuso {timeZone} (
          {timeZoneName(timeZone, now)}).
        </p>
      </div>
      {lost && (
        <Alert role="status" className="max-w-3xl">
          <InfoIcon aria-hidden />
          <AlertTitle>Você não vê mais o uso desse time</AlertTitle>
          <AlertDescription>Ele foi apagado, ou você deixou de ser maintainer. Este é o seu uso.</AlertDescription>
        </Alert>
      )}
      <p role="status" className="sr-only">
        {report && !usage.isPlaceholderData && announcement(report)}
      </p>
      {usage.isError && <LoadError what="o uso" error={usage.error} onRetry={() => void usage.refetch()} />}
      {usage.isPending && <UsageSkeleton />}
      {report && (
        <div
          aria-busy={usage.isPlaceholderData}
          className={cn(
            "flex flex-col gap-8 transition-opacity motion-reduce:transition-none",
            usage.isPlaceholderData && "opacity-50"
          )}
        >
          <UsageResult report={report} query={query} />
        </div>
      )}
      {query.teamId && <TeamBudgetSummary teamId={query.teamId} />}
      {scope === ORGANIZATION && allows(me, "budgets:manage") && <BudgetsBlock />}
    </SettingsSection>
  )
}

/** O que o leitor de tela ouve quando o resultado muda. */
function announcement(report: UsageReport): string {
  if (isUnused(report)) {
    return "Nenhum uso neste período."
  }
  const { runSeconds, cpuSeconds } = report.totals
  return `Uso atualizado: ${formatHours(runSeconds)} horas ligada e ${formatHours(cpuSeconds)} vCPU·h.`
}

function UsageResult({ report, query }: { report: UsageReport; query: UsageQuery }) {
  const since = measuredFrom(report)
  const unused = isUnused(report)
  return (
    <>
      {since && (
        <p className="flex items-start gap-2 text-sm">
          <InfoIcon aria-hidden className="mt-0.5 size-4 shrink-0 text-muted-foreground" />
          Medindo desde {formatDayAndYear(since)}. Antes disso não há dados.
        </p>
      )}
      {unused && <p className="text-sm text-muted-foreground">Nenhum uso neste período.</p>}
      {!unused && (
        <>
          {report.unknownResources && (
            <Alert role="note" className="max-w-3xl">
              <TriangleAlertIcon aria-hidden />
              <AlertTitle>vCPU·h e GB·h estão incompletos</AlertTitle>
              <AlertDescription>
                De algumas sandboxes só se sabe o tempo ligada, e não os recursos que reservaram.
                {report.currency !== undefined && " O custo real é maior."}
              </AlertDescription>
            </Alert>
          )}
          <UsageSummary totals={report.totals} currency={report.currency} />
          <UsageSources totals={report.totals} />
          {report.teams && <UsageByTeam teams={report.teams} currency={report.currency} />}
          {report.days && <UsageByDay days={report.days} />}
          <ExportButton query={query} />
        </>
      )}
    </>
  )
}

function ExportButton({ query }: { query: UsageQuery }) {
  const file = useMutation({
    mutationFn: () => api.exportUsage(query),
    onSuccess: (blob) => {
      const link = document.createElement("a")
      link.href = URL.createObjectURL(blob)
      link.download = `uso_${query.from}_${query.to}.csv`
      link.click()
      URL.revokeObjectURL(link.href)
    },
    onError: toastError("O arquivo não foi baixado"),
  })
  return (
    <div className="flex flex-wrap items-center gap-3">
      <Button
        variant="outline"
        size="sm"
        className="pointer-coarse:h-11"
        disabled={file.isPending}
        onClick={() => file.mutate()}
      >
        <DownloadIcon data-icon="inline-start" />
        {file.isPending ? "Preparando…" : "Exportar CSV"}
      </Button>
      {query.scope !== MINE && (
        <p className="text-sm text-muted-foreground">Quem exporta fica registrado na auditoria.</p>
      )}
    </div>
  )
}

/** A forma do resumo e do gráfico enquanto carregam. */
function UsageSkeleton() {
  return (
    <div className="flex flex-col gap-8">
      <Skeleton className="h-56 w-full" />
      <Skeleton className="h-28 w-full" />
      <Skeleton className="h-44 w-full" />
    </div>
  )
}

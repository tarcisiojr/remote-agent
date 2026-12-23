import type { UsageTotals } from "@/lib/api"
import { formatMoney } from "@/lib/money"
import { count, formatCount, formatGBHours, formatHours, formatShare } from "@/lib/usage"
import { SettingsGroupBlock } from "../settings-section"

const list = (parts: (string | false)[]) => parts.filter(Boolean).join(", ")

/** Os totais do período, um por linha. */
export function UsageSummary({ totals, currency }: { totals: UsageTotals; currency?: string }) {
  const { sessions, tasks } = totals
  const rows: { label: string; value: string; details?: string[] }[] = [
    ...(totals.activePeople === undefined
      ? []
      : [{ label: "Pessoas ativas", value: formatCount(totals.activePeople) }]),
    {
      label: "Sessões",
      value: formatCount(sessions.total),
      details: [
        list([
          sessions.assisted > 0 && count(sessions.assisted, "acompanhada", "acompanhadas"),
          sessions.autonomous > 0 && count(sessions.autonomous, "autônoma", "autônomas"),
        ]),
        list(sessions.byAgent.map((a) => `${formatCount(a.count)} com ${a.agent || "agente não identificado"}`)),
      ],
    },
    {
      label: "Tarefas",
      value: formatCount(tasks.total),
      details: [
        list([
          tasks.done > 0 && count(tasks.done, "concluída", "concluídas"),
          tasks.failed > 0 && `${formatCount(tasks.failed)} com falha`,
          tasks.stopped > 0 && count(tasks.stopped, "parada", "paradas"),
          tasks.canceled > 0 && count(tasks.canceled, "cancelada na fila", "canceladas na fila"),
          tasks.active > 0 && `${formatCount(tasks.active)} em andamento`,
        ]),
      ],
    },
    { label: "Tempo ligada", value: `${formatHours(totals.runSeconds)} h`, details: ["Soma de todas as sandboxes"] },
    { label: "Processador", value: `${formatHours(totals.cpuSeconds)} vCPU·h` },
    { label: "Memória", value: `${formatGBHours(totals.memoryMbSeconds)} GB·h` },
    ...(currency === undefined ? [] : [{ label: "Custo estimado", value: formatMoney(totals.cost ?? 0, currency) }]),
  ]
  return (
    <SettingsGroupBlock title="Resumo">
      <dl className="divide-y divide-border border-y border-border text-sm">
        {rows.map((r) => (
          <div key={r.label} className="grid grid-cols-[8rem_1fr] gap-x-4 py-2 sm:grid-cols-[8rem_9rem_1fr]">
            <dt className="text-muted-foreground">{r.label}</dt>
            <dd className="font-medium tabular-nums">{r.value}</dd>
            {r.details?.filter(Boolean).map((detail) => (
              <dd key={detail} className="col-start-2 text-muted-foreground tabular-nums sm:col-start-3">
                {detail}
              </dd>
            ))}
          </div>
        ))}
      </dl>
      <p className="max-w-[65ch] text-sm text-muted-foreground">
        Processador e memória são o que as sandboxes reservaram enquanto ligadas, não o que consumiram.
      </p>
      {currency !== undefined && (
        <p className="max-w-[65ch] text-sm text-muted-foreground">
          Custo estimado: o que as sandboxes reservaram ligadas, pelo preço atual. Não inclui o uso do modelo, disco nem
          rede.
        </p>
      )}
    </SettingsGroupBlock>
  )
}

const SOURCES = [
  { kind: "person", label: "Pessoas" },
  { kind: "task", label: "Tarefas" },
  { kind: "reserve", label: "Reservas" },
] as const

/** Quanto do tempo ligada foi de pessoas, de tarefas e de sandboxes à espera de uma. */
export function UsageSources({ totals }: { totals: UsageTotals }) {
  if (totals.runSeconds === 0) {
    return null
  }
  return (
    <SettingsGroupBlock title="De onde vem o tempo">
      <dl className="flex flex-col gap-3 text-sm">
        {SOURCES.map(({ kind, label }) => {
          const seconds = totals.byKind[kind]
          return (
            <div key={kind} className="grid grid-cols-[5rem_1fr_8rem] items-center gap-x-4">
              <dt className="text-muted-foreground">{label}</dt>
              <dd aria-hidden className="h-2">
                {seconds > 0 && (
                  <div
                    className="h-full min-w-0.5 rounded-r-sm bg-chart-5"
                    style={{ width: `${(seconds / totals.runSeconds) * 100}%` }}
                  />
                )}
              </dd>
              <dd className="text-right tabular-nums">
                <span className="font-medium">{formatHours(seconds)} h</span>{" "}
                <span className="inline-block w-12 text-muted-foreground">
                  {formatShare(seconds, totals.runSeconds)}
                </span>
              </dd>
            </div>
          )
        })}
      </dl>
      <p className="max-w-[65ch] text-sm text-muted-foreground">
        Reservas são sandboxes que a plataforma deixa prontas para a próxima tarefa.
      </p>
    </SettingsGroupBlock>
  )
}

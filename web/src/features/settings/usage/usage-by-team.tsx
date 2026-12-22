import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table"
import { useIsMobile } from "@/hooks/use-mobile"
import type { UsageTeam } from "@/lib/api"
import { formatAmount } from "@/lib/money"
import { formatCount, formatGBHours, formatHours } from "@/lib/usage"
import { cn } from "@/lib/utils"
import { SettingsGroupBlock } from "../settings-section"

interface Column {
  label: string
  value: (t: UsageTeam) => string
}

const COLUMNS: Column[] = [
  { label: "Pessoas", value: (t) => formatCount(t.activePeople ?? 0) },
  { label: "Sessões", value: (t) => formatCount(t.sessions.total) },
  { label: "Tarefas", value: (t) => formatCount(t.tasks.total) },
  { label: "Ligada (h)", value: (t) => formatHours(t.runSeconds) },
  { label: "vCPU·h", value: (t) => formatHours(t.cpuSeconds) },
  { label: "GB·h", value: (t) => formatGBHours(t.memoryMbSeconds) },
]

const nameOf = (t: UsageTeam) =>
  t.kind === "personal" ? "Pessoal, sem time" : t.kind === "deleted" ? "Times apagados" : (t.name ?? "")
const keyOf = (t: UsageTeam) => t.teamId ?? t.kind

/** O uso de cada time, do que mais reservou processador ao que menos. */
export function UsageByTeam({ teams, currency }: { teams: UsageTeam[]; currency?: string }) {
  const columns =
    currency === undefined
      ? COLUMNS
      : [...COLUMNS, { label: `Custo (${currency})`, value: (t: UsageTeam) => formatAmount(t.cost ?? 0) }]
  const narrow = useIsMobile()
  return (
    <SettingsGroupBlock title="Por time">
      {narrow ? <TeamList teams={teams} columns={columns} /> : <TeamTable teams={teams} columns={columns} />}
      <p className="max-w-[65ch] text-sm text-muted-foreground">
        Quem usou em mais de um time conta em cada um deles, e uma vez só no total da organização.
      </p>
    </SettingsGroupBlock>
  )
}

function TeamTable({ teams, columns }: { teams: UsageTeam[]; columns: Column[] }) {
  return (
    <Table aria-label="Uso por time">
      <TableHeader>
        <TableRow>
          <TableHead>Time</TableHead>
          {columns.map((c) => (
            <TableHead key={c.label} className="text-right">
              {c.label}
            </TableHead>
          ))}
        </TableRow>
      </TableHeader>
      <TableBody>
        {teams.map((t) => (
          <TableRow key={keyOf(t)}>
            <TableHead
              scope="row"
              className={cn("w-full font-normal whitespace-normal", t.kind !== "team" && "text-muted-foreground")}
            >
              {nameOf(t)}
            </TableHead>
            {columns.map((c) => (
              <TableCell key={c.label} className="text-right tabular-nums">
                {c.value(t)}
              </TableCell>
            ))}
          </TableRow>
        ))}
      </TableBody>
    </Table>
  )
}

/** No celular, um time embaixo do outro: a tabela não caberia sem rolar de lado. */
function TeamList({ teams, columns }: { teams: UsageTeam[]; columns: Column[] }) {
  return (
    <ul aria-label="Uso por time" className="divide-y divide-border border-y border-border text-sm">
      {teams.map((t) => (
        <li key={keyOf(t)} className="flex flex-col gap-2 py-3">
          <p className={cn("font-medium break-words", t.kind !== "team" && "text-muted-foreground")}>{nameOf(t)}</p>
          <dl className="grid grid-cols-3 gap-x-4 gap-y-2">
            {columns.map((c) => (
              <div key={c.label}>
                <dt className="text-xs text-muted-foreground">{c.label}</dt>
                <dd className="tabular-nums">{c.value(t)}</dd>
              </div>
            ))}
          </dl>
        </li>
      ))}
    </ul>
  )
}

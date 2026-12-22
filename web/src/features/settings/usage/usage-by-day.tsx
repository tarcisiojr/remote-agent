import { useState, type KeyboardEvent, type PointerEvent } from "react"

import { Button } from "@/components/ui/button"
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table"
import { useIsMobile } from "@/hooks/use-mobile"
import type { UsageDay } from "@/lib/api"
import {
  axisTop,
  formatGBHours,
  formatHours,
  formatShortDay,
  pointLabel,
  usagePoints,
  type UsagePoint,
} from "@/lib/usage"
import { cn } from "@/lib/utils"
import { SettingsGroupBlock } from "../settings-section"

/** Mais que um mês em barras de um dia não cabe na largura de um celular. */
const NARROW_DAYS = 31

/** O processador reservado ao longo do período, em barras ou em tabela. */
export function UsageByDay({ days }: { days: UsageDay[] }) {
  const weekly = useIsMobile() && days.length > NARROW_DAYS
  const [table, setTable] = useState(false)
  const points = usagePoints(days, weekly)
  return (
    <SettingsGroupBlock
      title={weekly ? "Por semana" : "Por dia"}
      action={
        <Button variant="outline" size="sm" className="pointer-coarse:h-11" onClick={() => setTable(!table)}>
          {table ? "Ver em barras" : "Ver em tabela"}
        </Button>
      }
    >
      {/* A chave descarta o dia escolhido quando o período muda. */}
      {table ? (
        <PointTable points={points} weekly={weekly} />
      ) : (
        <PointBars key={`${points[0]?.from} ${points.length}`} points={points} weekly={weekly} />
      )}
    </SettingsGroupBlock>
  )
}

const describe = (p: UsagePoint) =>
  `${pointLabel(p)}: ${formatHours(p.cpuSeconds)} vCPU·h, ${formatGBHours(p.memoryMbSeconds)} GB·h, ${formatHours(p.runSeconds)} h ligada`

/**
 * As barras são um controle só: as setas, o ponteiro e o toque escolhem uma, e a
 * linha de cima diz os números dela. Sem escolha, mostra a maior.
 */
function PointBars({ points, weekly }: { points: UsagePoint[]; weekly: boolean }) {
  const [picked, setPicked] = useState<number>()
  const last = points.length - 1
  const peak = points.reduce((best, p, i) => (p.cpuSeconds > points[best].cpuSeconds ? i : best), 0)
  const current = picked ?? peak
  const top = axisTop(points[peak].cpuSeconds / 3600) * 3600

  const onKeyDown = (e: KeyboardEvent) => {
    const to: Record<string, number> = {
      ArrowLeft: current - 1,
      ArrowDown: current - 1,
      ArrowRight: current + 1,
      ArrowUp: current + 1,
      Home: 0,
      End: last,
    }
    if (e.key in to) {
      e.preventDefault()
      setPicked(Math.min(last, Math.max(0, to[e.key])))
    }
  }
  const onPointer = (e: PointerEvent<HTMLElement>) => {
    const { left, width } = e.currentTarget.getBoundingClientRect()
    setPicked(Math.min(last, Math.max(0, Math.floor(((e.clientX - left) / width) * points.length))))
  }

  return (
    <div className="flex flex-col gap-2 text-sm">
      <p className="min-h-10 tabular-nums sm:min-h-5">
        {picked === undefined && <span className="text-muted-foreground">Maior uso, </span>}
        {describe(points[current])}
      </p>
      <div className="grid grid-cols-[auto_1fr] gap-x-2">
        <div
          aria-hidden
          className="flex h-36 flex-col justify-between text-right text-xs text-muted-foreground tabular-nums"
        >
          <span className="-translate-y-1/2">{formatHours(top)}</span>
          <span className="translate-y-1/2">0</span>
        </div>
        <div
          role="slider"
          tabIndex={0}
          aria-label={weekly ? "vCPU·h por semana" : "vCPU·h por dia"}
          aria-valuemin={1}
          aria-valuemax={points.length}
          aria-valuenow={current + 1}
          aria-valuetext={describe(points[current])}
          className="flex h-36 touch-pan-y items-end gap-px border-y border-t-border border-b-input outline-none focus-visible:ring-3 focus-visible:ring-ring/50 sm:gap-0.5"
          onKeyDown={onKeyDown}
          onPointerDown={onPointer}
          onPointerMove={onPointer}
          onPointerLeave={(e) => e.pointerType === "mouse" && setPicked(undefined)}
        >
          {points.map((p, i) => (
            <div key={p.from} className="flex h-full min-w-0 flex-1 items-end justify-center">
              <div
                data-bar
                className={cn(
                  "w-full max-w-6 rounded-t-sm",
                  i === picked ? "bg-primary" : "bg-chart-5/70",
                  p.cpuSeconds > 0 && "min-h-0.5"
                )}
                style={{ height: `${(p.cpuSeconds / top) * 100}%` }}
              />
            </div>
          ))}
        </div>
        <div aria-hidden className="col-start-2 flex justify-between pt-1.5 text-xs text-muted-foreground tabular-nums">
          <span>{formatShortDay(points[0].from)}</span>
          <span>{formatShortDay(points[last].to)}</span>
        </div>
      </div>
      <p className="text-xs text-muted-foreground">Altura das barras em vCPU·h.</p>
    </div>
  )
}

function PointTable({ points, weekly }: { points: UsagePoint[]; weekly: boolean }) {
  return (
    <Table aria-label={weekly ? "Uso por semana" : "Uso por dia"}>
      <TableHeader>
        <TableRow>
          <TableHead>{weekly ? "Semana" : "Dia"}</TableHead>
          <TableHead className="text-right">Ligada (h)</TableHead>
          <TableHead className="text-right">vCPU·h</TableHead>
          <TableHead className="text-right">GB·h</TableHead>
        </TableRow>
      </TableHeader>
      <TableBody>
        {points.map((p) => (
          <TableRow key={p.from}>
            <TableHead scope="row" className="w-full font-normal whitespace-normal">
              {pointLabel(p)}
            </TableHead>
            <TableCell className="text-right tabular-nums">{formatHours(p.runSeconds)}</TableCell>
            <TableCell className="text-right tabular-nums">{formatHours(p.cpuSeconds)}</TableCell>
            <TableCell className="text-right tabular-nums">{formatGBHours(p.memoryMbSeconds)}</TableCell>
          </TableRow>
        ))}
      </TableBody>
    </Table>
  )
}

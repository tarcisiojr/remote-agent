import { useQuery } from "@tanstack/react-query"

import { Button } from "@/components/ui/button"
import { Skeleton } from "@/components/ui/skeleton"
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table"
import { api } from "@/lib/api"
import { queryKeys } from "@/lib/query-keys"
import { clockText, sizeText } from "@/lib/recordings"
import { LoadError } from "../settings/load-error"
import { SettingsGroupBlock } from "../settings/settings-section"

const MOMENT = new Intl.DateTimeFormat("pt-BR", { dateStyle: "short", timeStyle: "short" })
const DAY = new Intl.DateTimeFormat("pt-BR", { dateStyle: "short" })

/** Quanto as gravações de cada pessoa ocupam, para quem administra. Nada diz o que há nelas. */
export function StoredRecordings({ onOpenRules }: { onOpenRules: () => void }) {
  const { data, error, isPending, refetch } = useQuery({
    queryKey: queryKeys.storedRecordings,
    queryFn: () => api.listStoredRecordings(),
  })
  const total = data?.reduce((sum, r) => sum + r.bytes, 0) ?? 0
  return (
    <SettingsGroupBlock
      title="Gravações de sessões"
      action={
        <Button variant="outline" size="sm" className="pointer-coarse:h-11" onClick={onOpenRules}>
          Mudar em Segurança
        </Button>
      }
    >
      <p className="max-w-[65ch] text-sm text-pretty text-muted-foreground">
        Você vê de quem são, quando começaram e quanto ocupam, e não o que há nelas. Para apagá-las antes, diminua o
        prazo em Segurança: vale na hora também para as que já existem.
      </p>
      {error && <LoadError what="as gravações" error={error} onRetry={() => void refetch()} />}
      {isPending && <Skeleton className="h-16 w-full" />}
      {data?.length === 0 && <p className="text-sm">Nenhuma gravação guardada.</p>}
      {!!data?.length && (
        <>
          <p className="text-sm tabular-nums">
            {data.length === 1 ? "1 gravação" : `${data.length} gravações`}, {sizeText(total)} no total.
          </p>
          <div className="max-h-96 overflow-auto">
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>Pessoa</TableHead>
                  <TableHead>Começou em</TableHead>
                  <TableHead className="text-right">Duração</TableHead>
                  <TableHead className="text-right">Tamanho</TableHead>
                  <TableHead>Some em</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {data.map((r, i) => (
                  <TableRow key={i} className="tabular-nums">
                    <TableCell title={r.ownerEmail}>{r.ownerName || r.ownerEmail}</TableCell>
                    <TableCell>
                      {MOMENT.format(new Date(r.startedAt))}
                      {r.recording && " (gravando)"}
                    </TableCell>
                    <TableCell className="text-right">{clockText(r.durationMs / 1000)}</TableCell>
                    <TableCell className="text-right">{sizeText(r.bytes)}</TableCell>
                    <TableCell>{DAY.format(new Date(r.expiresAt))}</TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          </div>
        </>
      )}
    </SettingsGroupBlock>
  )
}

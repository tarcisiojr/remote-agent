import { useId, useState } from "react"
import { useMutation, useQueryClient } from "@tanstack/react-query"
import { DownloadIcon } from "lucide-react"

import { OptionSelect } from "@/components/option-select"
import { Button } from "@/components/ui/button"
import { Field, FieldLabel } from "@/components/ui/field"
import { Input } from "@/components/ui/input"
import { Spinner } from "@/components/ui/spinner"
import { api, type AuditExportFormat } from "@/lib/api"
import { queryKeys } from "@/lib/query-keys"
import { toastError } from "@/lib/toast-error"
import { browserTimeZone, dayIn } from "@/lib/usage"

const FORMATS: { value: AuditExportFormat; label: string }[] = [
  { value: "csv", label: "CSV, para planilhas" },
  { value: "jsonl", label: "JSON Lines, para sistemas" },
]
const DAY = 86_400_000

/** Baixa a auditoria de um período; os dias são os do fuso de quem pede. */
export function AuditExport({ onDone }: { onDone: () => void }) {
  const id = useId()
  const queryClient = useQueryClient()
  const today = dayIn(browserTimeZone(), new Date())
  const [from, setFrom] = useState(() => dayIn(browserTimeZone(), new Date(Date.now() - 29 * DAY)))
  const [to, setTo] = useState(today)
  const [format, setFormat] = useState<AuditExportFormat>("csv")
  const file = useMutation({
    mutationFn: () => api.exportAudit({ format, from: startOf(from), before: startOf(to, 1) }),
    onSuccess: (blob) => {
      const link = document.createElement("a")
      link.href = URL.createObjectURL(blob)
      link.download = `auditoria_${from}_${to}.${format}`
      link.click()
      URL.revokeObjectURL(link.href)
    },
    onError: toastError("O arquivo não foi baixado"),
    // A própria exportação é a ação mais nova da lista.
    onSettled: () => queryClient.invalidateQueries({ queryKey: queryKeys.audit }),
  })
  return (
    <form
      aria-label="Exportar a auditoria"
      className="flex flex-col gap-4 rounded-lg border border-border p-4"
      onSubmit={(e) => {
        e.preventDefault()
        file.mutate()
      }}
    >
      <div className="flex flex-wrap gap-4">
        <Field className="w-full sm:w-40">
          <FieldLabel htmlFor={`${id}-from`}>De</FieldLabel>
          <Input
            id={`${id}-from`}
            type="date"
            required
            autoFocus
            max={to || today}
            className="tabular-nums dark:scheme-dark pointer-coarse:h-11"
            value={from}
            onChange={(e) => setFrom(e.target.value)}
          />
        </Field>
        <Field className="w-full sm:w-40">
          <FieldLabel htmlFor={`${id}-to`}>Até</FieldLabel>
          <Input
            id={`${id}-to`}
            type="date"
            required
            min={from}
            max={today}
            className="tabular-nums dark:scheme-dark pointer-coarse:h-11"
            value={to}
            onChange={(e) => setTo(e.target.value)}
          />
        </Field>
        <Field className="w-full sm:w-60">
          <FieldLabel htmlFor={`${id}-format`}>Formato</FieldLabel>
          <OptionSelect
            id={`${id}-format`}
            options={FORMATS}
            value={format}
            onChange={(value) => setFormat(value as AuditExportFormat)}
          />
        </Field>
      </div>
      <p className="max-w-[65ch] text-sm text-pretty text-muted-foreground">
        Traz todas as ações do período, e não só as que o filtro mostra. Textos digitados e nomes de sessão não saem.
        Quem exporta fica registrado aqui.
      </p>
      <div className="flex flex-wrap gap-2">
        <Button type="submit" size="sm" className="pointer-coarse:h-11" disabled={file.isPending}>
          {file.isPending ? <Spinner data-icon="inline-start" /> : <DownloadIcon data-icon="inline-start" />}
          {file.isPending ? "Preparando…" : "Baixar arquivo"}
        </Button>
        <Button type="button" variant="ghost" size="sm" className="pointer-coarse:h-11" onClick={onDone}>
          Fechar
        </Button>
      </div>
    </form>
  )
}

/** A meia-noite do dia no fuso do navegador, `plus` dias depois. */
function startOf(day: string, plus = 0): string {
  const [y, m, d] = day.split("-").map(Number)
  return new Date(y, m - 1, d + plus).toISOString()
}

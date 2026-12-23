import { useId, useRef, useState } from "react"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { NetworkIcon, UploadIcon } from "lucide-react"
import { toast } from "sonner"

import { OptionSelect } from "@/components/option-select"
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert"
import { Button } from "@/components/ui/button"
import { Field, FieldGroup, FieldLabel } from "@/components/ui/field"
import { Input } from "@/components/ui/input"
import { Spinner } from "@/components/ui/spinner"
import { api, type NetworkRequest } from "@/lib/api"
import { queryKeys } from "@/lib/query-keys"
import { formatRelative } from "@/lib/session-status"
import { toastError } from "@/lib/toast-error"
import { LoadError } from "../load-error"
import { SettingsGroupBlock } from "../settings-section"

const PERIODS = [
  { value: "7", label: "7 dias" },
  { value: "30", label: "30 dias" },
  { value: "90", label: "90 dias" },
  { value: "forever", label: "Sem prazo" },
]

/** Para quem é o pedido: "o time Pagamentos" ou "o blueprint API". */
const audience = (r: NetworkRequest) => (r.teamId ? `o time ${r.team}` : `o blueprint ${r.blueprint}`)

/** Destinos que as pessoas pediram para um blueprint ou um time; sem nenhum à espera, não aparece. */
export function NetworkRequests() {
  const list = useQuery({
    queryKey: queryKeys.networkRequests,
    queryFn: () => api.listNetworkRequests(),
    refetchInterval: 15_000,
  })
  const [answered, setAnswered] = useState("")
  const status = useRef<HTMLParagraphElement>(null)
  const waiting = list.data?.filter((r) => r.status === "pending") ?? []
  if (waiting.length === 0 && !answered && !list.isError) return null
  return (
    <SettingsGroupBlock title="Pedidos">
      {list.isError && !list.data && (
        <LoadError what="os pedidos" error={list.error} onRetry={() => void list.refetch()} />
      )}
      <p
        ref={status}
        tabIndex={-1}
        role="status"
        className="max-w-xl text-sm text-muted-foreground outline-none empty:sr-only"
      >
        {answered}
      </p>
      {waiting.length > 0 && (
        <ul
          aria-label="Pedidos à espera"
          className="flex max-w-xl flex-col divide-y divide-border border-y border-border"
        >
          {waiting.map((r) => (
            <RequestRow
              key={r.id}
              request={r}
              onAnswered={(text) => {
                setAnswered(text)
                status.current?.focus() // a linha que tinha o foco some
              }}
            />
          ))}
        </ul>
      )}
    </SettingsGroupBlock>
  )
}

function RequestRow({ request: r, onAnswered }: { request: NetworkRequest; onAnswered: (text: string) => void }) {
  const [answer, setAnswer] = useState<"approve" | "reject">()
  const opener = useRef<HTMLDivElement>(null)
  return (
    <li className="flex flex-col gap-2 py-3">
      <div className="flex flex-col gap-0.5">
        <span className="font-mono text-sm break-all">{r.host}</span>
        <span className="text-xs text-muted-foreground">
          {r.mine ? "Você" : r.requestedBy}, para {audience(r)}, {formatRelative(new Date(r.createdAt), new Date())}
        </span>
      </div>
      <p className="text-sm break-words whitespace-pre-line">{r.reason}</p>
      {r.internal && (
        <Alert role="note">
          <NetworkIcon aria-hidden className="text-warning!" />
          <AlertTitle>Leva à rede interna da empresa</AlertTitle>
          <AlertDescription>
            Aprovado, os agentes passam a falar com este serviço interno. Confirme se ele pode receber esse acesso.
          </AlertDescription>
        </Alert>
      )}
      {r.outsideList && (
        <p className="text-sm text-muted-foreground">
          A lista deste blueprint não inclui o destino: aprovado, ele só passa a valer quando quem cuida do blueprint o
          incluir.
        </p>
      )}
      {!answer && (
        <div ref={opener} className="flex flex-wrap gap-2">
          <Button
            variant="outline"
            size="sm"
            className="pointer-coarse:h-11"
            aria-label={`Aprovar ${r.host} para ${audience(r)}`}
            onClick={() => setAnswer("approve")}
          >
            Aprovar…
          </Button>
          <Button
            variant="ghost"
            size="sm"
            className="pointer-coarse:h-11"
            aria-label={`Recusar ${r.host} para ${audience(r)}`}
            onClick={() => setAnswer("reject")}
          >
            Recusar…
          </Button>
        </div>
      )}
      {answer && (
        <AnswerForm
          request={r}
          approve={answer === "approve"}
          onAnswered={onAnswered}
          onClose={() => setAnswer(undefined)}
        />
      )}
    </li>
  )
}

function AnswerForm({
  request: r,
  approve,
  onAnswered,
  onClose,
}: {
  request: NetworkRequest
  approve: boolean
  onAnswered: (text: string) => void
  onClose: () => void
}) {
  const id = useId()
  const queryClient = useQueryClient()
  const [period, setPeriod] = useState("90")
  const [note, setNote] = useState("")
  const send = useMutation({
    mutationFn: () => {
      if (!approve) return api.rejectNetworkRequest(r.id, note.trim())
      const time = period === "forever" ? { forever: true } : { days: Number(period) }
      return api.approveNetworkRequest(r.id, { ...time, note: note.trim() })
    },
    onSuccess: () => {
      const text = approve
        ? `${r.host} liberado para ${audience(r)}.`
        : `Pedido de ${r.host} recusado. A pessoa foi avisada.`
      toast.success(approve ? "Destino liberado" : "Pedido recusado")
      onAnswered(text)
    },
    onError: toastError("Não foi possível responder ao pedido"),
    // Se outra pessoa respondeu antes, a lista nova já não traz o pedido.
    onSettled: () => queryClient.invalidateQueries({ queryKey: queryKeys.network }),
  })
  return (
    <form
      aria-label={approve ? `Aprovar ${r.host}` : `Recusar ${r.host}`}
      className="flex max-w-md flex-col gap-3"
      onSubmit={(e) => {
        e.preventDefault()
        send.mutate()
      }}
      onKeyDown={(e) => {
        if (e.key === "Escape" && !e.defaultPrevented) onClose()
      }}
    >
      {approve && (
        <div className="flex flex-col gap-1.5 text-sm">
          <p>
            {r.teamId
              ? `As sandboxes do time ${r.team} passam a alcançar`
              : `Todas as pessoas que usam o blueprint ${r.blueprint} passam a alcançar`}{" "}
            <span className="font-mono wrap-anywhere">{r.host}</span>
            {r.host.startsWith(".") && " e todos os subdomínios dele"}.
          </p>
          {r.acceptsUploads && (
            <p className="flex gap-1.5">
              <UploadIcon aria-hidden className="mt-0.5 size-4 shrink-0 text-warning" />
              Este destino recebe arquivos de qualquer pessoa. Código e dados podem sair por ele.
            </p>
          )}
        </div>
      )}
      <FieldGroup className="gap-3">
        {approve && (
          <Field>
            <FieldLabel htmlFor={`${id}-period`}>Por quanto tempo</FieldLabel>
            <OptionSelect id={`${id}-period`} autoFocus options={PERIODS} value={period} onChange={setPeriod} />
          </Field>
        )}
        <Field>
          <FieldLabel htmlFor={`${id}-note`}>Recado (opcional)</FieldLabel>
          <Input
            id={`${id}-note`}
            autoFocus={!approve}
            className="pointer-coarse:h-11"
            maxLength={500}
            autoComplete="off"
            value={note}
            onChange={(e) => setNote(e.target.value)}
          />
        </Field>
      </FieldGroup>
      <div className="flex flex-wrap gap-2">
        <Button type="submit" size="sm" className="pointer-coarse:h-11" disabled={send.isPending}>
          {send.isPending && <Spinner data-icon="inline-start" />}
          {approve ? "Aprovar pedido" : "Recusar pedido"}
        </Button>
        <Button type="button" variant="ghost" size="sm" className="pointer-coarse:h-11" onClick={onClose}>
          Cancelar
        </Button>
      </div>
    </form>
  )
}

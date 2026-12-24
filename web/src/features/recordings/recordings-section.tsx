import { lazy, Suspense, useEffect, useRef, useState } from "react"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { ArrowLeftIcon, VideoIcon, DownloadIcon, PlayIcon } from "lucide-react"
import { toast } from "sonner"

import { Badge } from "@/components/ui/badge"
import { Button, buttonVariants } from "@/components/ui/button"
import { Empty, EmptyDescription, EmptyHeader, EmptyMedia, EmptyTitle } from "@/components/ui/empty"
import { Skeleton } from "@/components/ui/skeleton"
import { api, type Recording } from "@/lib/api"
import { formatUntil } from "@/lib/duration"
import { queryKeys } from "@/lib/query-keys"
import { clockText, RECORDING_ENDS, sizeText } from "@/lib/recordings"
import { toastError } from "@/lib/toast-error"
import { cn } from "@/lib/utils"
import { ConfirmDeleteButton } from "../settings/confirm-delete-button"
import { LoadError } from "../settings/load-error"
import { SettingsSection } from "../settings/settings-section"

// Traz o terminal (xterm), que é grande: só ao abrir uma gravação.
const RecordingPlayer = lazy(() => import("./recording-player"))

const MOMENT = new Intl.DateTimeFormat("pt-BR", { dateStyle: "short", timeStyle: "short" })
/** Com uma em andamento, o tamanho e o fim aparecem neste intervalo. */
const LIVE_MS = 10_000

/** As gravações da pessoa: rever, baixar e apagar. */
export function RecordingsSection() {
  const queryClient = useQueryClient()
  const [open, setOpen] = useState<Recording>()
  // A que a pessoa acabou de fechar: o foco volta à linha dela.
  const [closed, setClosed] = useState<string>()
  const list = useQuery({
    queryKey: queryKeys.recordings,
    queryFn: () => api.listRecordings(),
    refetchInterval: ({ state }) => (state.data?.some((r) => r.recording) ? LIVE_MS : false),
  })
  const remove = useMutation({
    mutationFn: (r: Recording) => api.deleteRecording(r.id),
    onSuccess: () => {
      setOpen(undefined)
      toast.success("Gravação apagada")
    },
    onError: toastError("Não foi possível apagar a gravação"),
    onSettled: () => queryClient.invalidateQueries({ queryKey: queryKeys.recordings }),
  })
  return (
    <SettingsSection
      id="recordings"
      title="Gravações"
      description="As sessões que você gravou. Só você as vê: quem administra sabe que existem e quanto ocupam, e não abre nenhuma. Elas ficam depois de a sandbox ser apagada e somem no prazo ou com a sua conta."
    >
      {open ? (
        <Opened
          recording={open}
          onBack={() => {
            setClosed(open.id)
            setOpen(undefined)
          }}
          onDelete={() => remove.mutate(open)}
          deleting={remove.isPending}
        />
      ) : (
        <>
          {list.isError && <LoadError what="as gravações" error={list.error} onRetry={() => void list.refetch()} />}
          {list.isPending && <Skeleton className="h-24 w-full" />}
          {list.data?.length === 0 && (
            <Empty className="border border-dashed border-border">
              <EmptyHeader>
                <EmptyMedia variant="icon">
                  <VideoIcon />
                </EmptyMedia>
                <EmptyTitle>Nenhuma gravação</EmptyTitle>
                <EmptyDescription>
                  Com uma sessão aberta, use Gravar no cabeçalho. O botão aparece se a sua organização e o seu time
                  deixam gravar.
                </EmptyDescription>
              </EmptyHeader>
            </Empty>
          )}
          {!!list.data?.length && (
            <ul className="flex flex-col divide-y divide-border border-y border-border">
              {list.data.map((r) => (
                <RecordingRow
                  key={r.id}
                  recording={r}
                  focus={closed === r.id}
                  deleting={remove.isPending}
                  onOpen={() => setOpen(r)}
                  onDelete={() => remove.mutate(r)}
                />
              ))}
            </ul>
          )}
        </>
      )}
    </SettingsSection>
  )
}

const nameOf = (r: Recording) => `${r.sandboxTitle}, ${r.session}, de ${MOMENT.format(new Date(r.startedAt))}`

function RecordingRow({
  recording: r,
  focus,
  deleting,
  onOpen,
  onDelete,
}: {
  recording: Recording
  focus: boolean
  deleting: boolean
  onOpen: () => void
  onDelete: () => void
}) {
  const empty = r.durationMs === 0 && r.bytes === 0
  return (
    <li className="flex flex-wrap items-center gap-x-3 gap-y-1 py-2.5">
      <div className="flex min-w-52 flex-1 flex-col gap-0.5">
        <div className="flex min-w-0 flex-wrap items-center gap-x-2 gap-y-1 text-sm">
          <span className="min-w-0 truncate font-medium">{r.sandboxTitle}</span>
          <span className="min-w-0 truncate font-mono text-[0.8125rem] text-muted-foreground">{r.session}</span>
          {r.recording && <Badge variant="secondary">gravando</Badge>}
        </div>
        <Details recording={r} />
      </div>
      <div className="flex items-center gap-1">
        <Button
          variant="outline"
          size="sm"
          autoFocus={focus}
          className="pointer-coarse:h-11"
          disabled={empty}
          aria-label={`Ver a gravação ${nameOf(r)}`}
          onClick={onOpen}
        >
          <PlayIcon data-icon="inline-start" />
          Ver
        </Button>
        {!empty && <DownloadLink recording={r} />}
        <DeleteButton recording={r} disabled={deleting} onDelete={onDelete} />
      </div>
    </li>
  )
}

function Details({ recording: r }: { recording: Recording }) {
  return (
    <p className="text-xs text-pretty text-muted-foreground tabular-nums">
      {MOMENT.format(new Date(r.startedAt))} · {clockText(r.durationMs / 1000)} · {sizeText(r.bytes)} · some{" "}
      {formatUntil(new Date(r.expiresAt), new Date())}
      {r.end && r.end !== "stopped" && ` · ${RECORDING_ENDS[r.end]}`}
    </p>
  )
}

function DownloadLink({ recording: r }: { recording: Recording }) {
  return (
    <a
      href={api.recordingDownloadUrl(r)}
      download={`gravacao-${r.startedAt.slice(0, 10)}.cast`}
      aria-label={`Baixar a gravação ${nameOf(r)}`}
      title="Baixar (.cast). O arquivo sai sem cifra."
      className={cn(buttonVariants({ variant: "ghost", size: "icon-sm" }), "pointer-coarse:size-11")}
    >
      <DownloadIcon />
    </a>
  )
}

function DeleteButton({
  recording: r,
  disabled,
  onDelete,
}: {
  recording: Recording
  disabled: boolean
  onDelete: () => void
}) {
  return (
    <ConfirmDeleteButton
      label={`Apagar a gravação ${nameOf(r)}`}
      title="Apagar a gravação?"
      description={`${r.recording ? "A sessão deixa de ser gravada, e o" : "O"} que foi gravado some, sem volta. O que você já baixou continua com você.`}
      confirmLabel="Apagar"
      className=""
      disabled={disabled}
      onConfirm={onDelete}
    />
  )
}

function Opened({
  recording: r,
  deleting,
  onBack,
  onDelete,
}: {
  recording: Recording
  deleting: boolean
  onBack: () => void
  onDelete: () => void
}) {
  const back = useRef<HTMLButtonElement>(null)
  useEffect(() => back.current?.focus(), [])
  return (
    <div className="flex flex-col gap-3">
      <div className="flex flex-wrap items-center gap-x-3 gap-y-1">
        <Button
          ref={back}
          variant="ghost"
          size="icon-sm"
          className="pointer-coarse:size-11"
          aria-label="Voltar às gravações"
          title="Voltar às gravações"
          onClick={onBack}
        >
          <ArrowLeftIcon />
        </Button>
        <div className="flex min-w-52 flex-1 flex-col gap-0.5">
          <h3 className="flex min-w-0 flex-wrap items-center gap-x-2 text-sm font-semibold">
            <span className="min-w-0 truncate">{r.sandboxTitle}</span>
            <span className="min-w-0 truncate font-mono text-[0.8125rem] font-normal text-muted-foreground">
              {r.session}
            </span>
          </h3>
          <Details recording={r} />
        </div>
        <div className="flex items-center gap-1">
          <DownloadLink recording={r} />
          <DeleteButton recording={r} disabled={deleting} onDelete={onDelete} />
        </div>
      </div>
      <Suspense fallback={<Skeleton className="h-96 w-full" />}>
        <RecordingPlayer id={r.id} />
      </Suspense>
      <p className="max-w-[65ch] text-xs text-pretty text-muted-foreground">
        A tela vem da sandbox, e o que roda nela pode mostrar o que quiser: uma gravação não prova o que aconteceu.
        {r.recording && " Ela ainda está sendo gravada: abra de novo para ver o que veio depois."}
      </p>
    </div>
  )
}

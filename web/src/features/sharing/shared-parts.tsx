import { useEffect, useRef, useState } from "react"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { AppWindowIcon, DownloadIcon, FileDiffIcon, PaperclipIcon, UnplugIcon } from "lucide-react"
import { toast } from "sonner"

import { Button } from "@/components/ui/button"
import { Sheet, SheetContent, SheetDescription, SheetHeader, SheetTitle } from "@/components/ui/sheet"
import { Skeleton } from "@/components/ui/skeleton"
import { Spinner } from "@/components/ui/spinner"
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs"
import { FileDiffView, FileList, summary, Timeline } from "@/features/changes/changes-sheet"
import { LoadError } from "@/features/settings/load-error"
import { api, ApiError, type ChangedFile, type SharedAttachment, type SharedSession, type SharePart } from "@/lib/api"
import { formatBytes } from "@/lib/attachments"
import { openPreview } from "@/lib/preview"
import { queryKeys } from "@/lib/query-keys"
import { formatRelative } from "@/lib/session-status"
import { toastError } from "@/lib/toast-error"

/** Cada leitura roda git na sandbox do dono. */
const REFRESH_MS = 10_000
type Panel = Exclude<SharePart, "preview">
const LABEL: Record<Panel, string> = { changes: "Mudanças", attachments: "Anexos" }

/** O que o dono mostra além da tela. O que ele deixa de mostrar sai na hora, com um aviso. */
export function SharedParts({ share, now }: { share: SharedSession; now: Date }) {
  const [open, setOpen] = useState<Panel>()
  const allowed: Record<SharePart, boolean> = {
    changes: share.canSeeChanges,
    attachments: share.canSeeAttachments,
    preview: !!share.previewPort,
  }
  if (open && !allowed[open]) {
    setOpen(undefined)
  }
  useLost(share, allowed)
  const button = (part: Panel, Icon: typeof FileDiffIcon) =>
    allowed[part] && (
      <Button variant="outline" size="sm" className="pointer-coarse:h-11" onClick={() => setOpen(part)}>
        <Icon data-icon="inline-start" />
        {LABEL[part]}
      </Button>
    )
  return (
    <>
      {button("changes", FileDiffIcon)}
      {button("attachments", PaperclipIcon)}
      {allowed.preview && <OpenApp share={share} />}
      <Sheet open={!!open} onOpenChange={(on) => !on && setOpen(undefined)}>
        <SheetContent className="gap-0 data-[side=right]:w-full data-[side=right]:sm:max-w-2xl">
          {open === "changes" && <Changes share={share} now={now} />}
          {open === "attachments" && <Attachments share={share} now={now} />}
        </SheetContent>
      </Sheet>
    </>
  )
}

/** Abre a aplicação que o dono escolheu ou diz que ela não está no ar. */
function OpenApp({ share }: { share: SharedSession }) {
  const open = useMutation({
    mutationFn: () => openPreview(() => api.openSharedPreview(share.id).then((r) => r.url)),
    onError: toastError("Não foi possível abrir a aplicação"),
  })
  useRecheck(open.error)
  if (!share.previewUp) {
    return (
      <p role="status" className="flex items-center gap-1.5 text-xs text-muted-foreground">
        <UnplugIcon aria-hidden className="size-3.5 shrink-0" />A aplicação não está no ar
      </p>
    )
  }
  return (
    <Button
      variant="outline"
      size="sm"
      className="pointer-coarse:h-11"
      disabled={open.isPending}
      onClick={() => open.mutate()}
    >
      {open.isPending ? <Spinner data-icon="inline-start" /> : <AppWindowIcon data-icon="inline-start" />}
      Abrir a aplicação
    </Button>
  )
}

/** Avisa do que o dono deixou de mostrar, e não guarda o que já tinha vindo. */
function useLost({ id, ownerName }: SharedSession, { changes, attachments, preview }: Record<SharePart, boolean>) {
  const queryClient = useQueryClient()
  const before = useRef({ changes, attachments, preview })
  useEffect(() => {
    const lost = (["changes", "attachments"] as const).filter(
      (part) => before.current[part] && !{ changes, attachments }[part]
    )
    if (before.current.preview && !preview) {
      toast.info(`${ownerName} fechou a aplicação para você`)
    }
    before.current = { changes, attachments, preview }
    if (lost.length > 0) {
      const what = lost.map((part) => (part === "changes" ? "as mudanças" : "os anexos")).join(" e ")
      toast.info(`${ownerName} não mostra mais ${what}`)
    }
    if (lost.includes("changes")) queryClient.removeQueries({ queryKey: queryKeys.sharedChanges(id) })
    if (lost.includes("attachments")) queryClient.removeQueries({ queryKey: queryKeys.sharedAttachments(id) })
  }, [id, ownerName, changes, attachments, preview, queryClient])
  useEffect(
    () => () => {
      queryClient.removeQueries({ queryKey: queryKeys.sharedChanges(id) })
      queryClient.removeQueries({ queryKey: queryKeys.sharedAttachments(id) })
    },
    [id, queryClient]
  )
}

/** Uma recusa por falta de permissão chega antes da lista de convites: ela é relida já. */
function useRecheck(error: Error | null) {
  const queryClient = useQueryClient()
  useEffect(() => {
    if (error instanceof ApiError && (error.status === 403 || error.status === 404)) {
      void queryClient.invalidateQueries({ queryKey: queryKeys.sharedSessions })
    }
  }, [error, queryClient])
}

function Changes({ share, now }: { share: SharedSession; now: Date }) {
  const [selected, setSelected] = useState<ChangedFile>()
  const changes = useQuery({
    queryKey: queryKeys.sharedChanges(share.id),
    queryFn: () => api.getSharedChanges(share.id),
    refetchInterval: REFRESH_MS,
    gcTime: 0,
  })
  useRecheck(changes.error)
  if (selected) {
    return (
      <FileDiffView
        file={selected}
        queryKey={queryKeys.sharedFileDiff(share.id, selected.path)}
        load={() => api.getSharedFileDiff(share.id, selected.path)}
        onBack={() => setSelected(undefined)}
      />
    )
  }
  const { data } = changes
  return (
    <>
      <SheetHeader className="pr-12">
        <SheetTitle>Mudanças</SheetTitle>
        <SheetDescription>
          {data?.repo ? summary(data) : `O que mudou na sandbox de ${share.ownerName}. Só leitura.`}
        </SheetDescription>
      </SheetHeader>
      {changes.isPending && <Skeleton className="mx-4 h-40" />}
      {changes.isError && (
        <div className="px-4 pb-3">
          <LoadError what="as mudanças" error={changes.error} onRetry={() => void changes.refetch()} />
        </div>
      )}
      {data && (
        <Tabs defaultValue="files" className="min-h-0 flex-1 gap-0">
          <TabsList variant="line" className="mx-4 w-auto justify-start border-b border-border pb-0">
            <TabsTrigger value="files" className="flex-none">
              Arquivos <span className="text-muted-foreground tabular-nums">{data.files.length}</span>
            </TabsTrigger>
            <TabsTrigger value="commits" className="flex-none">
              Commits <span className="text-muted-foreground tabular-nums">{data.commits.length}</span>
            </TabsTrigger>
          </TabsList>
          <TabsContent value="files" className="min-h-0 overflow-y-auto overscroll-contain px-2 py-2">
            <FileList changes={data} onOpen={setSelected} />
          </TabsContent>
          <TabsContent value="commits" className="min-h-0 overflow-y-auto overscroll-contain px-4 py-3">
            {data.commits.length > 0 ? (
              <Timeline changes={data} now={now} />
            ) : (
              <p className="text-sm text-muted-foreground">Nenhum commit ainda.</p>
            )}
          </TabsContent>
        </Tabs>
      )}
    </>
  )
}

function Attachments({ share, now }: { share: SharedSession; now: Date }) {
  const list = useQuery({
    queryKey: queryKeys.sharedAttachments(share.id),
    queryFn: () => api.listSharedAttachments(share.id),
    refetchInterval: REFRESH_MS,
    gcTime: 0,
  })
  useRecheck(list.error)
  return (
    <>
      <SheetHeader className="pr-12">
        <SheetTitle>Anexos</SheetTitle>
        <SheetDescription>
          Arquivos da pasta de anexos desta sessão. {share.ownerName} pode ter enviado, ou um programa da sandbox pode
          ter posto ali. A plataforma não os verifica: abra só o que você espera.
        </SheetDescription>
      </SheetHeader>
      {list.isPending && <Skeleton className="mx-4 h-24" />}
      {list.isError && (
        <div className="px-4 pb-3">
          <LoadError what="os anexos" error={list.error} onRetry={() => void list.refetch()} />
        </div>
      )}
      {list.data?.length === 0 && <p className="px-4 text-sm text-muted-foreground">Nenhum anexo nesta sessão.</p>}
      {list.data && list.data.length > 0 && (
        <ul className="min-h-0 flex-1 overflow-y-auto overscroll-contain px-4 pb-4">
          {list.data.map((file) => (
            <AttachmentRow key={file.id} shareId={share.id} file={file} now={now} />
          ))}
        </ul>
      )}
    </>
  )
}

function AttachmentRow({ shareId, file, now }: { shareId: string; file: SharedAttachment; now: Date }) {
  // Fechar o painel, ou perder a permissão, também para o download daqui.
  const abort = useRef<AbortController>(undefined)
  useEffect(() => () => abort.current?.abort(), [])
  const download = useMutation({
    mutationFn: async () => {
      const { signal } = (abort.current = new AbortController())
      const blob = await api.downloadSharedAttachment(shareId, file.id, signal)
      if (signal.aborted) return
      const link = document.createElement("a")
      link.href = URL.createObjectURL(blob)
      link.download = file.name
      link.click()
      window.setTimeout(() => URL.revokeObjectURL(link.href), 60_000)
    },
    onError: (error) => {
      if (!abort.current?.signal.aborted) {
        toastError(`Não foi possível baixar ${file.name}`)(error)
      }
    },
  })
  useRecheck(download.error)
  return (
    <li className="flex items-center gap-3 border-b border-border py-2 last:border-b-0">
      <div className="min-w-0 flex-1">
        <p className="truncate font-mono text-xs" title={file.name}>
          <bdi>{file.name}</bdi>
        </p>
        <p className="text-xs text-muted-foreground tabular-nums">
          {formatBytes(file.size)} · <time dateTime={file.at}>{formatRelative(new Date(file.at), now)}</time>
        </p>
      </div>
      <Button
        variant="outline"
        size="sm"
        className="pointer-coarse:h-11"
        aria-label={`Baixar ${file.name}`}
        disabled={download.isPending}
        onClick={() => download.mutate()}
      >
        {download.isPending ? <Spinner data-icon="inline-start" /> : <DownloadIcon data-icon="inline-start" />}
        Baixar
      </Button>
    </li>
  )
}

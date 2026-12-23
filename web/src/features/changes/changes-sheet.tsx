import { useState, type ComponentType } from "react"
import { useQuery } from "@tanstack/react-query"
import {
  ArrowLeftIcon,
  BotIcon,
  CircleCheckIcon,
  CircleXIcon,
  FileDiffIcon,
  GitCommitHorizontalIcon,
  GlobeIcon,
  HistoryIcon,
  MessageSquareTextIcon,
  PencilIcon,
  PlugIcon,
  SquareChevronRightIcon,
  TriangleAlertIcon,
} from "lucide-react"

import { Button } from "@/components/ui/button"
import { Sheet, SheetContent, SheetDescription, SheetHeader, SheetTitle, SheetTrigger } from "@/components/ui/sheet"
import { Skeleton } from "@/components/ui/skeleton"
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs"
import { usePanel, type PanelProps } from "@/features/header/use-panel"
import { LoadError } from "@/features/settings/load-error"
import { api, type BrowserPrint, type ChangedFile, type FileDiff, type WorkspaceChanges } from "@/lib/api"
import { queryKeys } from "@/lib/query-keys"
import { formatRelative } from "@/lib/session-status"
import { cn } from "@/lib/utils"
import { PrintList, PrintView } from "./prints"
import { FILE_STATUS, parseDiff, timeline, type DiffLineKind, type TimelineKind } from "./model"

const KIND_ICON: Record<TimelineKind, ComponentType<{ className?: string }>> = {
  prompt: MessageSquareTextIcon,
  edit: PencilIcon,
  command: SquareChevronRightIcon,
  web: GlobeIcon,
  subagent: BotIcon,
  platform: PlugIcon,
  failure: TriangleAlertIcon,
  done: CircleCheckIcon,
  error: CircleXIcon,
  commit: GitCommitHorizontalIcon,
  "platform-event": HistoryIcon,
}

const ALERT_KINDS = new Set<TimelineKind>(["failure", "error"])

/**
 * Botão "Mudanças" do cabeçalho: abre o que o agente fez (linha do tempo) e o
 * que mudou no repositório, com o diff de cada arquivo, e os prints do navegador
 * da sandbox, se houver. Tudo o que vem da
 * sandbox é exibido como texto.
 */
export function ChangesSheet({ ref, menu, sandboxId, now }: PanelProps & { sandboxId: string; now: Date }) {
  const [open, setOpen] = usePanel(ref)
  return (
    <Sheet open={open} onOpenChange={setOpen}>
      {!menu && (
        <SheetTrigger
          render={
            <Button
              variant="ghost"
              size="sm"
              aria-label="Mudanças: o que o agente fez"
              title="Mudanças: o que o agente fez"
              className="pointer-coarse:h-11 pointer-coarse:min-w-11"
            >
              <FileDiffIcon data-icon="inline-start" />
              <span className="hidden @min-[60rem]/header:inline">Mudanças</span>
            </Button>
          }
        />
      )}
      <SheetContent finalFocus={menu} className="gap-0 data-[side=right]:w-full data-[side=right]:sm:max-w-2xl">
        {open && <ChangesBody sandboxId={sandboxId} now={now} />}
      </SheetContent>
    </Sheet>
  )
}

function ChangesBody({ sandboxId, now }: { sandboxId: string; now: Date }) {
  const [selected, setSelected] = useState<ChangedFile | null>(null)
  const [print, setPrint] = useState<BrowserPrint | null>(null)
  const [tab, setTab] = useState("timeline")
  const changes = useQuery({
    queryKey: queryKeys.changes(sandboxId),
    queryFn: () => api.getChanges(sandboxId),
    refetchInterval: 10_000,
  })
  const work = useQuery({ queryKey: queryKeys.work(sandboxId), queryFn: () => api.getWork(sandboxId) })
  const prints = useQuery({
    queryKey: queryKeys.prints(sandboxId),
    queryFn: () => api.listPrints(sandboxId),
    refetchInterval: 10_000,
  })
  if (print) {
    // O da lista diz onde ele já saiu.
    const current = prints.data?.find((p) => p.id === print.id) ?? print
    return <PrintView print={current} now={now} onBack={() => setPrint(null)} />
  }
  if (selected) {
    return (
      <FileDiffView
        file={selected}
        queryKey={queryKeys.fileDiff(sandboxId, selected.path)}
        load={() => api.getFileDiff(sandboxId, selected.path)}
        onBack={() => setSelected(null)}
      />
    )
  }
  const data = changes.data
  // Quem não usa o navegador não vê nada sobre ele.
  const printsFailed = prints.isError && !prints.data
  const hasPrints = (prints.data?.length ?? 0) > 0 || printsFailed || tab === "prints"
  const printList = printsFailed ? (
    <LoadError what="os prints" error={prints.error} onRetry={() => void prints.refetch()} />
  ) : (
    <PrintList prints={prints.data ?? []} now={now} onOpen={setPrint} />
  )
  return (
    <>
      <SheetHeader className="pr-12">
        <SheetTitle>Mudanças</SheetTitle>
        <SheetDescription>{data ? summary(data) : "O que o agente fez e o que mudou no repositório."}</SheetDescription>
      </SheetHeader>
      {changes.isPending && <Skeleton className="mx-4 h-40" />}
      {changes.isError && (
        <div className="px-4">
          <LoadError what="as mudanças" error={changes.error} onRetry={() => void changes.refetch()} />
        </div>
      )}
      {/* Os prints ficam na plataforma: aparecem também com a sandbox desligada. */}
      {changes.isError && !data && hasPrints && (
        <section aria-label="Prints" className="min-h-0 flex-1 overflow-y-auto overscroll-contain px-4 py-4">
          {printList}
        </section>
      )}
      {data && (
        <Tabs value={tab} onValueChange={(value) => setTab(String(value))} className="min-h-0 flex-1 gap-0">
          <TabsList variant="line" className="mx-4 w-auto justify-start border-b border-border pb-0">
            <TabsTrigger value="timeline" className="flex-none">
              Linha do tempo
            </TabsTrigger>
            <TabsTrigger value="files" className="flex-none">
              Arquivos <span className="text-muted-foreground tabular-nums">{data.files.length}</span>
            </TabsTrigger>
            {hasPrints && (
              <TabsTrigger value="prints" className="flex-none">
                Prints <span className="text-muted-foreground tabular-nums">{prints.data?.length}</span>
              </TabsTrigger>
            )}
          </TabsList>
          <TabsContent value="timeline" className="min-h-0 overflow-y-auto overscroll-contain px-4 py-3">
            <Timeline changes={data} audit={work.data?.activity} now={now} />
          </TabsContent>
          <TabsContent value="files" className="min-h-0 overflow-y-auto overscroll-contain px-2 py-2">
            <FileList changes={data} onOpen={setSelected} />
          </TabsContent>
          {hasPrints && (
            <TabsContent value="prints" className="min-h-0 overflow-y-auto overscroll-contain px-4 py-4">
              {printList}
            </TabsContent>
          )}
        </Tabs>
      )}
    </>
  )
}

export function summary(c: WorkspaceChanges): string {
  if (!c.repo) return "O workspace não é um repositório git; aparece só o que o agente fez."
  const branch = c.branch ? `Branch ${c.branch}` : "Sem branch"
  const base = c.base ? `, comparada com ${c.base}` : ", só o que não foi commitado"
  return `${branch}${base}.`
}

export function Timeline({
  changes,
  audit,
  now,
}: {
  changes: WorkspaceChanges
  audit?: Parameters<typeof timeline>[1]
  now: Date
}) {
  const items = timeline(changes, audit)
  if (items.length === 0) {
    return (
      <p className="text-sm text-muted-foreground">
        Nada registrado ainda. As instruções, os arquivos editados, os comandos e os commits aparecem aqui.
      </p>
    )
  }
  return (
    <ol className="flex flex-col">
      {items.map((item) => {
        const Icon = KIND_ICON[item.kind]
        return (
          <li key={item.key} className="flex gap-3 py-2">
            <Icon
              aria-hidden
              className={cn(
                "mt-0.5 size-4 shrink-0",
                ALERT_KINDS.has(item.kind) ? "text-destructive" : "text-muted-foreground"
              )}
            />
            <div className="flex min-w-0 flex-1 flex-col gap-0.5">
              <div className="flex items-baseline justify-between gap-3">
                <span className="text-sm">
                  {item.title}
                  {item.subagent && <span className="text-muted-foreground"> · subagente</span>}
                </span>
                <time
                  dateTime={item.at}
                  title={new Date(item.at).toLocaleString("pt-BR")}
                  className="shrink-0 text-xs text-muted-foreground tabular-nums"
                >
                  {formatRelative(new Date(item.at), now)}
                </time>
              </div>
              {item.detail && (
                <span
                  className={cn(
                    "line-clamp-3 text-xs break-words text-muted-foreground",
                    item.code && "font-mono break-all"
                  )}
                >
                  {item.detail}
                </span>
              )}
              {item.session && <span className="text-xs text-muted-foreground/80">Sessão {item.session}</span>}
            </div>
          </li>
        )
      })}
    </ol>
  )
}

export function FileList({ changes, onOpen }: { changes: WorkspaceChanges; onOpen: (f: ChangedFile) => void }) {
  if (changes.files.length === 0) {
    return (
      <p className="px-2 py-1 text-sm text-muted-foreground">
        {changes.repo ? `Nada mudou${changes.base ? ` desde ${changes.base}` : ""}.` : "Sem repositório git."}
      </p>
    )
  }
  return (
    <>
      <ul className="flex flex-col">
        {changes.files.map((f) => (
          <li key={f.path}>
            <button
              type="button"
              onClick={() => onOpen(f)}
              className="flex w-full items-center gap-3 rounded-md px-2 py-2 text-left transition-colors duration-150 hover:bg-accent focus-visible:outline-2 focus-visible:outline-ring pointer-coarse:py-3"
            >
              <span
                title={FILE_STATUS[f.status].label}
                className="w-4 shrink-0 text-center font-mono text-xs font-semibold text-muted-foreground"
              >
                {FILE_STATUS[f.status].letter}
              </span>
              <span className="min-w-0 flex-1 truncate font-mono text-xs" dir="rtl" title={f.path}>
                <bdi>{f.path}</bdi>
              </span>
              <Counts file={f} />
            </button>
          </li>
        ))}
      </ul>
      {changes.truncated && (
        <p className="px-2 pt-2 text-xs text-muted-foreground">A lista parou no limite; há mais arquivos mudados.</p>
      )}
    </>
  )
}

function Counts({ file }: { file: ChangedFile }) {
  if (file.binary) return <span className="shrink-0 text-xs text-muted-foreground">binário</span>
  return (
    <span className="shrink-0 font-mono text-xs tabular-nums">
      <span className="text-success">+{file.added}</span> <span className="text-destructive">−{file.removed}</span>
    </span>
  )
}

const LINE_STYLE: Record<DiffLineKind, string> = {
  add: "bg-success/10",
  remove: "bg-destructive/10",
  hunk: "bg-muted text-muted-foreground",
  context: "",
  meta: "text-muted-foreground",
}

export function FileDiffView({
  file,
  queryKey,
  load,
  onBack,
}: {
  file: ChangedFile
  queryKey: readonly string[]
  load: () => Promise<FileDiff>
  onBack: () => void
}) {
  const diff = useQuery({ queryKey, queryFn: load })
  return (
    <>
      <SheetHeader className="flex-row items-center gap-2 pr-12">
        <Button variant="ghost" size="icon-sm" aria-label="Voltar aos arquivos" onClick={onBack}>
          <ArrowLeftIcon />
        </Button>
        <div className="flex min-w-0 flex-col gap-0.5">
          <SheetTitle className="truncate font-mono text-sm" title={file.path}>
            {file.path}
          </SheetTitle>
          <SheetDescription>
            {FILE_STATUS[file.status].label}
            {file.oldPath && <span className="font-mono"> · antes {file.oldPath}</span>}
          </SheetDescription>
        </div>
      </SheetHeader>
      {diff.isPending && <Skeleton className="mx-4 h-60" />}
      {diff.isError && (
        <div className="px-4">
          <LoadError what="o diff" error={diff.error} onRetry={() => void diff.refetch()} />
        </div>
      )}
      {diff.data &&
        (diff.data.binary || diff.data.patch === "" ? (
          <p className="px-4 text-sm text-muted-foreground">
            {diff.data.binary ? "Arquivo binário: sem diff de texto." : "Sem diferença de conteúdo."}
          </p>
        ) : (
          <div className="min-h-0 flex-1 overflow-auto overscroll-contain border-t border-border">
            <table className="w-full border-collapse font-mono text-xs leading-5">
              <tbody>
                {parseDiff(diff.data.patch).map((line, i) => (
                  <tr key={i} className={LINE_STYLE[line.kind]}>
                    <td className="w-10 pr-2 pl-3 text-right align-top text-muted-foreground/70 tabular-nums select-none">
                      {line.number}
                    </td>
                    <td className="pr-4 whitespace-pre">{line.text}</td>
                  </tr>
                ))}
              </tbody>
            </table>
            {diff.data.truncated && (
              <p className="px-4 py-3 text-xs text-muted-foreground">O diff é grande e foi cortado.</p>
            )}
          </div>
        ))}
    </>
  )
}

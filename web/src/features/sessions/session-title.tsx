import { useRef, useState, type ComponentType } from "react"
import { useQuery } from "@tanstack/react-query"
import {
  BellRingIcon,
  BookMarkedIcon,
  CalendarClockIcon,
  ChevronDownIcon,
  CircleDotIcon,
  ExternalLinkIcon,
  FileTextIcon,
  GitPullRequestIcon,
  LinkIcon,
} from "lucide-react"

import { Badge } from "@/components/ui/badge"
import { Button } from "@/components/ui/button"
import { Popover, PopoverContent, PopoverTrigger } from "@/components/ui/popover"
import { Skeleton } from "@/components/ui/skeleton"
import { LoadError } from "@/features/settings/load-error"
import { api, type AuditEntry, type SessionMode, type WorkLink } from "@/lib/api"
import { formatRelative, STATUS_LABEL } from "@/lib/session-status"
import { HIDDEN_DETAIL } from "@/lib/audit"
import { activityLabel, LINK_STATE, linkLabel, webUrl } from "@/lib/work"
import { cn } from "@/lib/utils"
import type { SessionView } from "./model"
import { SandboxProfileSummary } from "./sandbox-profile"
import { StatusIcon } from "./status-icon"
import { cutTitle } from "./title-cut"
import { queryKeys } from "@/lib/query-keys"

const KIND_ICON: Record<WorkLink["kind"], ComponentType<{ className?: string }>> = {
  issue: CircleDotIcon,
  change: GitPullRequestIcon,
  alert: BellRingIcon,
  schedule: CalendarClockIcon,
  document: FileTextIcon,
  link: LinkIcon,
}

/** Até este tamanho, o título e os detalhes cabem juntos no cabeçalho de 72rem. */
const SHORT_TITLE = 24
/** Até este, o botão do perfil novo já cabe no de 64rem, o de uma janela de 1280 px. */
const TINY_TITLE = 14

/** É assim que os commits, MRs e comentários do agente saem identificados. */
const MODE_TEXT: Record<SessionMode, string> = {
  assisted: "Assistida: você abriu esta sessão.",
  autonomous: "Autônoma: uma automação abriu esta sessão.",
}

/**
 * Nome da sessão no cabeçalho. Abre a que ela está ligada (issue, MR, alerta...)
 * e o que já aconteceu na sandbox.
 */
export function SessionTitle({
  session,
  requested,
  others,
  now,
}: {
  session: SessionView | null
  requested: { sandboxId: string; name: string }
  /** Títulos das outras sessões, para o corte não deixar dois iguais. */
  others: string[]
  now: Date
}) {
  const [open, setOpen] = useState(false)
  const panel = useRef<HTMLDivElement>(null)
  const work = useQuery({
    queryKey: queryKeys.work(requested.sandboxId),
    queryFn: () => api.getWork(requested.sandboxId),
    refetchInterval: open ? 5000 : 30_000,
    enabled: session !== null,
  })
  const profile = useQuery({
    queryKey: queryKeys.sandboxProfile(requested.sandboxId),
    queryFn: () => api.getSandboxProfile(requested.sandboxId),
    refetchInterval: 60_000,
    enabled: session !== null,
  })
  const name = session?.label ?? requested.name
  if (!session) {
    return (
      <h1 aria-label={name} className="min-w-0 text-[0.8rem]">
        <CutTitle title={name} others={others} />
      </h1>
    )
  }
  const outdated = profile.data?.outdated ?? false
  // Os detalhes só aparecem onde não tiram espaço do título.
  const details = cn("hidden", name.length <= SHORT_TITLE ? "@min-[72rem]/header:inline" : "@min-[96rem]/header:inline")
  const summary = (
    <SandboxProfileSummary
      sandboxId={requested.sandboxId}
      profile={profile}
      now={now}
      onApplied={() => panel.current?.focus()}
    />
  )
  return (
    <div className="flex min-w-0 items-center gap-1.5 @min-[30rem]/header:gap-2.5">
      <StatusIcon status={session.status} />
      <Popover open={open} onOpenChange={setOpen}>
        <h1 className="-ml-1.5 flex min-w-0">
          <PopoverTrigger
            render={
              <Button
                variant="ghost"
                size="sm"
                className="min-w-0 shrink justify-start px-1.5 pointer-coarse:h-11"
                aria-label={`${name}: vínculos e atividade${outdated ? "; há perfil novo" : ""}`}
              >
                <CutTitle title={name} others={others} />
                {session.sandboxLabel !== requested.sandboxId && (
                  <span className={cn(details, "shrink-[9999] truncate font-normal text-muted-foreground")}>
                    {session.sandboxLabel}
                  </span>
                )}
                {/* O aviso toma o lugar da seta: nada se move quando ele aparece. */}
                {outdated ? (
                  <BookMarkedIcon data-icon="inline-end" />
                ) : (
                  <ChevronDownIcon data-icon="inline-end" className="text-muted-foreground" />
                )}
              </Button>
            }
          />
        </h1>
        <PopoverContent
          ref={panel}
          aria-label="Vínculos e atividade da sessão"
          align="start"
          className="flex max-h-[70dvh] w-[28rem] max-w-[calc(100vw-1rem)] flex-col gap-4 overflow-y-auto overscroll-contain"
        >
          <p className="flex flex-col gap-1 text-xs text-muted-foreground">
            {/* O título pode estar cortado no cabeçalho: aqui ele vem inteiro. */}
            <span className="font-mono text-sm font-medium break-words text-foreground">{name}</span>
            <span>
              <span className="font-mono">{requested.sandboxId}</span> · {STATUS_LABEL[session.status]},{" "}
              {formatRelative(session.lastActivity, now)}
            </span>
            {session.mode && <span>{MODE_TEXT[session.mode]}</span>}
          </p>
          {work.isPending && <Skeleton className="h-24 w-full" />}
          {work.isError && <LoadError what="os vínculos" error={work.error} onRetry={() => void work.refetch()} />}
          {work.data && (
            <>
              {outdated && summary}
              <Links links={work.data.links} />
              {!outdated && summary}
              <Activity entries={work.data.activity} now={now} />
            </>
          )}
        </PopoverContent>
      </Popover>
      <span className="hidden shrink-0 font-mono text-xs text-muted-foreground @min-[96rem]/header:inline">
        {requested.sandboxId}
      </span>
      <span className={cn(details, "shrink-0 text-xs whitespace-nowrap text-muted-foreground")}>
        {STATUS_LABEL[session.status]} · {formatRelative(session.lastActivity, now)}
      </span>
      {/* Por último, para aparecer sem empurrar os vizinhos. */}
      {outdated && (
        <span className={cn(details, "shrink-0", name.length <= TINY_TITLE && "@min-[64rem]/header:inline")}>
          <Button variant="outline" size="sm" className="pointer-coarse:h-11" onClick={() => setOpen(true)}>
            Há perfil novo
          </Button>
        </span>
      )}
    </div>
  )
}

/** Título que, sem espaço, perde o meio e não o fim. O nome inteiro fica no nome acessível de quem o contém. */
function CutTitle({ title, others }: { title: string; others: string[] }) {
  const { head, tail, rest } = cutTitle(title, others)
  const shrinks = "min-w-[1ch] overflow-hidden text-ellipsis"
  return (
    <span className="flex min-w-0 font-mono font-semibold whitespace-pre">
      <span className={shrinks}>{head}</span>
      {tail && <span className="shrink-0">{tail}</span>}
      {rest && <span className={cn(shrinks, "shrink-[9999]")}>{rest}</span>}
    </span>
  )
}

function Links({ links }: { links: WorkLink[] }) {
  return (
    <section className="flex flex-col gap-1">
      <h2 className="text-sm font-medium">Vínculos</h2>
      {links.length === 0 ? (
        <p className="text-sm text-muted-foreground">
          Nada ligado a esta sandbox ainda. Issues, MRs, alertas e o que o agente registrar aparecem aqui.
        </p>
      ) : (
        <ul className="-mx-2 flex flex-col">
          {links.map((l) => (
            <li key={`${l.origin}-${l.url}-${l.createdAt}`}>
              <LinkRow link={l} />
            </li>
          ))}
        </ul>
      )}
    </section>
  )
}

function LinkRow({ link }: { link: WorkLink }) {
  const Icon = KIND_ICON[link.kind] ?? LinkIcon
  const href = webUrl(link.url)
  const body = (
    <>
      <Icon className="mt-0.5 size-4 shrink-0 text-muted-foreground" />
      <span className="flex min-w-0 flex-1 flex-col">
        <span className="line-clamp-2 text-sm break-words">{link.title || link.ref || link.url}</span>
        <span className="truncate text-xs text-muted-foreground">
          {link.origin && "Origem · "}
          {linkLabel(link)}
          {link.ref && <span className="font-mono"> {link.ref}</span>}
        </span>
        {link.titleHidden && <span className="text-xs text-muted-foreground">{HIDDEN_DETAIL}</span>}
      </span>
      {link.state && <Badge variant={link.state === "open" ? "outline" : "secondary"}>{LINK_STATE[link.state]}</Badge>}
      {href && <ExternalLinkIcon aria-hidden className="mt-1 size-3 shrink-0 text-muted-foreground" />}
    </>
  )
  const layout = "flex items-start gap-2.5 rounded-md px-2 py-2"
  if (!href) {
    return <div className={layout}>{body}</div>
  }
  return (
    <a
      href={href}
      target="_blank"
      rel="noreferrer"
      className={`${layout} transition-colors duration-150 hover:bg-accent focus-visible:outline-2 focus-visible:outline-ring`}
    >
      {body}
    </a>
  )
}

function Activity({ entries, now }: { entries: AuditEntry[]; now: Date }) {
  if (entries.length === 0) {
    return null
  }
  return (
    <section className="flex flex-col gap-2">
      <h2 className="text-sm font-medium">Atividade</h2>
      <ol className="flex flex-col gap-2">
        {entries.map((e) => (
          <li key={e.id} className="flex items-baseline justify-between gap-3">
            <span className="flex min-w-0 flex-col">
              <span className="text-sm">{activityLabel(e.action)}</span>
              {e.detail && <span className="line-clamp-2 text-xs break-words text-muted-foreground">{e.detail}</span>}
              {e.detailHidden && <span className="text-xs text-muted-foreground">{HIDDEN_DETAIL}</span>}
            </span>
            <time
              dateTime={e.at}
              title={new Date(e.at).toLocaleString("pt-BR")}
              className="shrink-0 text-xs text-muted-foreground"
            >
              {formatRelative(new Date(e.at), now)}
            </time>
          </li>
        ))}
      </ol>
    </section>
  )
}

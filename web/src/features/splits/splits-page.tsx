import { useEffect, useRef } from "react"
import { ArrowLeftIcon, PlusIcon, SplitIcon } from "lucide-react"

import { Button } from "@/components/ui/button"
import { Empty, EmptyContent, EmptyDescription, EmptyHeader, EmptyMedia, EmptyTitle } from "@/components/ui/empty"
import { Skeleton } from "@/components/ui/skeleton"
import { useMe } from "@/features/auth/auth-gate"
import { LoadError } from "@/features/settings/load-error"
import type { Split } from "@/lib/api"
import { allows } from "@/lib/permissions"
import { repoName } from "@/lib/repo-rule"
import { formatRelative } from "@/lib/session-status"
import { LookIcon } from "./look-icon"
import { progress, splitAsks, splitStatus } from "./model"
import { NewSplitForm } from "./split-form"
import { SplitView } from "./split-view"
import { useSplits } from "./use-splits"

/** O que está aberto na tela: a lista, uma divisão nova ou uma que já existe. */
export type SplitPlace = { at: "list" } | { at: "new" } | { at: "split"; id: string }

interface SplitsPageProps {
  place: SplitPlace
  onPlace: (place: SplitPlace) => void
  now: Date
  onOpenSession: (sandboxId: string, name: string) => void
  onShowSandbox: (sandboxId: string) => void
}

/** Tarefas divididas entre agentes: a lista, a criação e o acompanhamento num lugar só. */
export function SplitsPage({ place, onPlace, now, onOpenSession, onShowSandbox }: SplitsPageProps) {
  const back = useRef<HTMLButtonElement>(null)
  const key = place.at === "split" ? place.id : place.at
  const first = useRef(key)
  // O que foi clicado some com a troca: o foco vai para o começo do que abriu.
  useEffect(() => {
    if (first.current !== key) back.current?.focus()
    first.current = key
  }, [key])
  const list = () => onPlace({ at: "list" })
  if (place.at === "list") return <SplitList now={now} onPlace={onPlace} />
  return (
    <div className="mx-auto flex w-full max-w-4xl flex-col gap-4 p-4 pb-10">
      <Button
        ref={back}
        variant="ghost"
        size="sm"
        className="-ml-2 self-start text-muted-foreground pointer-coarse:h-11"
        onClick={list}
      >
        <ArrowLeftIcon data-icon="inline-start" />
        Tarefas divididas
      </Button>
      {place.at === "new" ? (
        <NewSplitForm onCreated={(id) => onPlace({ at: "split", id })} onCancel={list} />
      ) : (
        <SplitView
          key={place.id}
          id={place.id}
          now={now}
          onOpenSession={onOpenSession}
          onShowSandbox={onShowSandbox}
          onGone={list}
        />
      )}
    </div>
  )
}

function SplitList({ now, onPlace }: Pick<SplitsPageProps, "now" | "onPlace">) {
  const splits = useSplits()
  const creates = allows(useMe(), "agents:use")
  const divide = creates && (
    <Button size="sm" className="shrink-0 pointer-coarse:h-11" onClick={() => onPlace({ at: "new" })}>
      <PlusIcon data-icon="inline-start" />
      Dividir uma tarefa
    </Button>
  )
  if (splits.isPending) {
    return (
      <div className="flex flex-col gap-4 p-4" aria-busy="true" aria-label="Carregando as tarefas divididas">
        {Array.from({ length: 3 }, (_, i) => (
          <Skeleton key={i} className="h-10 w-full max-w-2xl" />
        ))}
      </div>
    )
  }
  if (splits.isError && !splits.data) {
    return (
      <div className="p-4">
        <LoadError what="as tarefas divididas" error={splits.error} onRetry={() => void splits.refetch()} />
      </div>
    )
  }
  if (splits.data.length === 0) {
    return (
      <Empty className="h-full">
        <EmptyHeader>
          <EmptyMedia variant="icon">
            <SplitIcon />
          </EmptyMedia>
          <EmptyTitle>Nenhuma tarefa dividida</EmptyTitle>
          <EmptyDescription>
            Divida um trabalho grande entre agentes: cada parte ganha a sua sandbox e o seu branch, e no fim outro
            agente junta tudo num MR ou PR. Um agente também pode propor a divisão, e nada começa sem você confirmar.
          </EmptyDescription>
        </EmptyHeader>
        {divide && <EmptyContent>{divide}</EmptyContent>}
      </Empty>
    )
  }
  // A ordenação mantém, dentro de cada grupo, a da API: da mais nova à mais antiga.
  const ordered = [...splits.data].sort((a, b) => Number(splitAsks(b)) - Number(splitAsks(a)))
  const asking = ordered.filter(splitAsks).length
  return (
    <div className="flex flex-col">
      <div className="flex min-h-11 items-center justify-between gap-3 px-4 py-1.5">
        <p className="text-xs text-muted-foreground">
          {asking > 0 && `${asking === 1 ? "1 espera você" : `${asking} esperam você`} · `}
          {ordered.length === 1 ? "1 tarefa" : `${ordered.length} tarefas`}
        </p>
        {divide}
      </div>
      <ul className="flex flex-col divide-y divide-border border-y border-border">
        {ordered.map((s) => (
          <li key={s.id}>
            <SplitRow split={s} now={now} onOpen={() => onPlace({ at: "split", id: s.id })} />
          </li>
        ))}
      </ul>
    </div>
  )
}

function SplitRow({ split, now, onOpen }: { split: Split; now: Date; onOpen: () => void }) {
  const status = splitStatus(split)
  return (
    <button
      type="button"
      onClick={onOpen}
      className="grid w-full grid-cols-[auto_1fr] items-center gap-x-2.5 gap-y-0.5 px-4 py-2.5 text-left transition-colors duration-150 hover:bg-accent focus-visible:bg-accent focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-ring sm:grid-cols-[auto_1fr_auto]"
    >
      <LookIcon look={status.look} />
      <span className="truncate text-sm font-medium">{split.title}</span>
      <span className="col-start-2 text-xs text-muted-foreground sm:col-start-3">
        <span className={status.look === "ask" ? "font-medium text-foreground" : undefined}>{status.label}</span>
        {` · ${formatRelative(new Date(split.updatedAt), now)}`}
      </span>
      <span className="col-start-2 min-w-0 truncate text-xs text-muted-foreground sm:col-end-4">
        {progress(split)} · <span className="font-mono">{repoName(split.repoUrl)}</span>
      </span>
    </button>
  )
}

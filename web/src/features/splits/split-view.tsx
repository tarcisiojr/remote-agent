import { useState } from "react"
import {
  CheckIcon,
  ChevronRightIcon,
  ExternalLinkIcon,
  RotateCcwIcon,
  SkipForwardIcon,
  SplitIcon,
  SquareIcon,
  TerminalIcon,
} from "lucide-react"

import { Button } from "@/components/ui/button"
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from "@/components/ui/collapsible"
import { Skeleton } from "@/components/ui/skeleton"
import { Spinner } from "@/components/ui/spinner"
import { useConnections } from "@/features/connections/use-connections"
import { ConfirmDeleteButton } from "@/features/settings/confirm-delete-button"
import { LoadError } from "@/features/settings/load-error"
import { api, type ApiError, type PartAction, type Split, type SplitPart } from "@/lib/api"
import { formatMoney } from "@/lib/money"
import { repoName } from "@/lib/repo-rule"
import { repoProvider, SCM } from "@/lib/scm"
import { cn } from "@/lib/utils"
import { LookIcon } from "./look-icon"
import {
  allParts,
  changesOf,
  isActive,
  JOIN_KEY,
  maySeparate,
  partAlert,
  partAsks,
  partMoves,
  partStatus,
  progress,
  splitStatus,
} from "./model"
import { ProposalForm } from "./split-form"
import { useSplit, useSplitAction } from "./use-splits"

interface ViewProps {
  id: string
  now: Date
  onOpenSession: (sandboxId: string, name: string) => void
  /** Mostra a sandbox na barra lateral, onde ela é retomada. */
  onShowSandbox: (sandboxId: string) => void
  onGone: () => void
}

/** Uma tarefa dividida: as partes, quem espera a pessoa, o gasto e o que revisar. */
export function SplitView({ id, onOpenSession, onShowSandbox, onGone }: ViewProps) {
  const query = useSplit(id)
  if (query.isPending) {
    return (
      <div className="flex flex-col gap-3" aria-busy="true" aria-label="Carregando a tarefa dividida">
        <Skeleton className="h-6 w-72 max-w-full" />
        <Skeleton className="h-24 w-full" />
      </div>
    )
  }
  if (query.isError && (!query.data || (query.error as ApiError).status === 404)) {
    return (query.error as ApiError).status === 404 ? (
      <p role="status" className="text-sm">
        Esta tarefa dividida não existe mais, ou é de outra pessoa.
      </p>
    ) : (
      <LoadError what="a tarefa dividida" error={query.error} onRetry={() => void query.refetch()} />
    )
  }
  const split = query.data
  if (split.state === "proposed") return <ProposalForm split={split} onDiscarded={onGone} />
  return <Progress split={split} onOpenSession={onOpenSession} onShowSandbox={onShowSandbox} onGone={onGone} />
}

function Progress({ split, onOpenSession, onShowSandbox, onGone }: { split: Split } & Omit<ViewProps, "id" | "now">) {
  const connections = useConnections().data
  const scm = SCM[repoProvider(split.repoUrl, connections)]
  const status = splitStatus(split)
  const separate = maySeparate(split)
  const changes = changesOf(split)
  const cancel = useSplitAction("Não foi possível cancelar", () => api.cancelSplit(split.id))
  const resume = useSplitAction("Não foi possível continuar", () => api.continueSplit(split.id))
  const apart = useSplitAction("Não foi possível separar", () => api.separateSplit(split.id))
  const remove = useSplitAction("Não foi possível apagar o registro", () => api.deleteSplit(split.id), onGone)
  const pending = cancel.isPending || resume.isPending || apart.isPending || remove.isPending

  return (
    <>
      <header className="flex flex-col gap-2">
        <h2 className="text-base font-semibold text-balance wrap-anywhere">{split.title}</h2>
        <p role="status" className="flex flex-wrap items-center gap-x-2 gap-y-1 text-sm">
          <LookIcon look={status.look} />
          <span className="font-medium">{status.label}</span>
          <span className="text-muted-foreground">
            {progress(split)}
            {split.cost?.cost !== undefined && split.cost.currency && (
              <span className="tabular-nums">
                {" · "}
                {formatMoney(split.cost.cost, split.cost.currency)} {isActive(split) ? "até agora" : "no total"}
                {split.cost.unknownResources && ", e o custo real é maior"}
              </span>
            )}
          </span>
        </p>
        <p className="text-xs wrap-anywhere text-muted-foreground">
          <span className="font-mono">
            {repoName(split.repoUrl)}
            {split.base && ` @ ${split.base}`}
          </span>
          {split.separate ? ` · um ${scm.short} por parte` : ` · um ${scm.short} com tudo`}
          {split.byAgent && " · proposta por um agente"}
        </p>
        {split.goal && <LongText label="O que vale para todas as partes" text={split.goal} />}
      </header>

      {split.held && (
        <div className="flex flex-col items-start gap-3 rounded-md border border-border p-3">
          <p className="max-w-prose text-sm text-pretty">
            A plataforma foi restaurada de um backup, e nada recomeça sozinho. Confira no {scm.name} o que as partes já
            enviaram antes de continuar: a que terminou depois da cópia pode ser refeita. As partes que faltam começam
            sem as suas variáveis.
          </p>
          <Button size="sm" className="pointer-coarse:h-11" disabled={pending} onClick={() => resume.mutate()}>
            {resume.isPending && <Spinner data-icon="inline-start" />}
            Continuar a tarefa
          </Button>
        </div>
      )}

      {changes.length > 0 && (
        <section aria-labelledby="split-changes" className="flex flex-col gap-1.5">
          <h3 id="split-changes" className="text-xs font-medium text-muted-foreground">
            Para revisar
          </h3>
          <ul className="flex flex-col gap-1">
            {changes.map((c) => (
              <li key={c.url}>
                <a
                  href={c.url}
                  target="_blank"
                  rel="noreferrer"
                  className="inline-flex max-w-full items-center gap-1.5 text-sm underline underline-offset-4 pointer-coarse:min-h-11"
                >
                  <span className="truncate">
                    {scm.short}: {c.title}
                  </span>
                  <ExternalLinkIcon aria-hidden className="size-3.5 shrink-0" />
                </a>
              </li>
            ))}
          </ul>
        </section>
      )}

      {!!split.leftOut?.length && (
        <section aria-labelledby="split-left-out" className="flex flex-col gap-1">
          <h3 id="split-left-out" className="text-sm font-medium">
            {split.leftOut.length === 1 ? "Um branch ficou" : `${split.leftOut.length} branches ficaram`} sem{" "}
            {scm.short}
          </h3>
          <p className="max-w-prose text-sm text-pretty text-muted-foreground">
            A sandbox foi apagada, e a plataforma não abre o {scm.short} sem ela. O trabalho está no {scm.name}: abra-o
            por lá.
          </p>
          <ul className="flex flex-col gap-0.5">
            {split.leftOut.map((branch) => (
              <li key={branch} className="font-mono text-xs break-all">
                {branch}
              </li>
            ))}
          </ul>
        </section>
      )}

      <section aria-label="Partes">
        <ul className="flex flex-col divide-y divide-border border-y border-border">
          {allParts(split).map((p) => (
            <li key={p.key}>
              <PartRow
                split={split}
                part={p}
                request={scm.short}
                onOpenSession={onOpenSession}
                onShowSandbox={onShowSandbox}
              />
            </li>
          ))}
          {!split.join && !split.separate && isActive(split) && (
            <li className="flex items-center gap-2.5 py-3 text-sm text-muted-foreground">
              <LookIcon look="wait" />
              <span>Etapa final: junta os branches e abre um {scm.short}, quando as partes terminarem.</span>
            </li>
          )}
        </ul>
      </section>

      <div className="flex flex-wrap items-center gap-2">
        {separate === "switch" && (
          <ConfirmDeleteButton
            label={`Ficar com um ${scm.short} por parte`}
            text={`Ficar com um ${scm.short} por parte`}
            icon={<SplitIcon data-icon="inline-start" />}
            className="border border-border"
            disabled={pending}
            title={`Ficar com um ${scm.short} por parte?`}
            description={`A etapa final não roda. A plataforma abre, como rascunho, o ${scm.short} de cada parte pronta que ainda não tem um, com o texto do agente e a nota de que você pediu. Não dá para voltar atrás.`}
            confirmLabel="Ficar com separados"
            onConfirm={() => apart.mutate()}
          />
        )}
        {separate === "missing" && (
          <Button
            variant="outline"
            size="sm"
            className="pointer-coarse:h-11"
            disabled={pending}
            onClick={() => apart.mutate()}
          >
            {apart.isPending ? <Spinner data-icon="inline-start" /> : <SplitIcon data-icon="inline-start" />}
            Abrir os {scm.short}s que faltam
          </Button>
        )}
        {isActive(split) && (
          <ConfirmDeleteButton
            label="Cancelar a tarefa"
            text="Cancelar a tarefa"
            icon={<SquareIcon data-icon="inline-start" />}
            className="text-destructive"
            disabled={pending}
            title="Cancelar a tarefa inteira?"
            description="Todas as partes param, e as sandboxes delas são suspensas. O que cada uma já fez continua na sandbox e no branch. Não dá para continuar depois."
            confirmLabel="Cancelar tudo"
            onConfirm={() => cancel.mutate()}
          />
        )}
        {!isActive(split) && !split.stopping && (
          <ConfirmDeleteButton
            label="Apagar o registro"
            text="Apagar o registro"
            className=""
            disabled={pending}
            title="Apagar o registro desta tarefa?"
            description="Ela some desta lista. As sandboxes e os branches das partes ficam."
            confirmLabel="Apagar registro"
            onConfirm={() => remove.mutate()}
          />
        )}
      </div>
    </>
  )
}

const ACTION_ERROR: Record<PartAction, string> = {
  retry: "Não foi possível refazer a parte",
  skip: "Não foi possível dispensar a parte",
  finish: "Não foi possível concluir a parte",
}

function PartRow({
  split,
  part,
  request,
  onOpenSession,
  onShowSandbox,
}: {
  split: Split
  part: SplitPart
  request: string
} & Pick<ViewProps, "onOpenSession" | "onShowSandbox">) {
  const status = partStatus(split, part)
  const moves = partMoves(split, part)
  const alert = partAlert(part)
  const asks = partAsks(split, part)
  const name = part.key === JOIN_KEY ? "Etapa final" : part.title
  const [failure, setFailure] = useState<PartAction>("finish")
  const move = useSplitAction(ACTION_ERROR[failure], (action: PartAction) => api.movePart(split.id, part.key, action))
  const run = (action: PartAction) => {
    setFailure(action)
    move.mutate(action)
  }
  const { sandboxId, session } = part
  const suspended = part.state === "running" && part.sandboxState === "suspended"
  const worked = part.state !== "failed" && part.state !== "skipped"
  // Sem moldura no primeiro botão, o texto dele alinha com o da parte.
  const framed = !!session || !!part.sandboxState || !!part.changeUrl || (!worked && moves.retry)
  return (
    <article aria-label={name} className="grid grid-cols-[auto_minmax(0,1fr)] gap-x-2.5 gap-y-1.5 py-3">
      <LookIcon look={status.look} className="mt-[3px]" />
      <div className="flex min-w-0 flex-col gap-1">
        <div className="flex flex-wrap items-baseline justify-between gap-x-3 gap-y-0.5">
          <h3 className="min-w-0 text-sm font-medium wrap-anywhere">{name}</h3>
          <p className="text-xs text-muted-foreground">
            <span className={asks ? "font-medium text-foreground" : undefined}>{status.label}</span>
            {part.attempt > 1 && ` · tentativa ${part.attempt}`}
          </p>
        </div>
        {alert?.text && <p className="line-clamp-3 text-sm wrap-anywhere">{alert.text}</p>}
        {part.detail && (
          <p
            className={
              part.state === "failed"
                ? "text-sm text-pretty wrap-anywhere text-destructive first-letter:uppercase"
                : "text-xs text-pretty wrap-anywhere text-muted-foreground first-letter:uppercase"
            }
          >
            {part.detail}
          </p>
        )}
        {part.state === "waiting" && split.held && (
          <p className="text-xs text-muted-foreground">Começa quando você continuar a tarefa.</p>
        )}
        {part.branch && part.state !== "waiting" && (
          <p className="font-mono text-xs break-all text-muted-foreground">
            {part.branch}
            {part.commit && ` · ${part.commit.slice(0, 7)}`}
          </p>
        )}
        {part.pastChanges?.map((url, i) => (
          <a
            key={url}
            href={url}
            target="_blank"
            rel="noreferrer"
            className="inline-flex max-w-full items-center gap-1.5 self-start text-xs underline underline-offset-4 pointer-coarse:min-h-11"
          >
            {request} de uma tentativa anterior
            {part.pastChanges!.length > 1 && ` (${i + 1})`}
            <ExternalLinkIcon aria-hidden className="size-3 shrink-0" />
          </a>
        ))}
        {part.text && <LongText label="O que foi pedido" text={part.text} />}
        {part.summary && <LongText label="O que o agente disse que fez" text={part.summary} />}
        <div className={cn("flex flex-wrap items-center gap-1.5 pt-1 empty:hidden", !framed && "-ml-2")}>
          {sandboxId && session && (
            <Button
              variant={alert ? "default" : "outline"}
              size="sm"
              className="pointer-coarse:h-11"
              aria-label={`${alert ? "Responder" : "Acompanhar"}: ${name}`}
              onClick={() => onOpenSession(sandboxId, session)}
            >
              <TerminalIcon data-icon="inline-start" />
              {alert ? "Responder" : "Acompanhar"}
            </Button>
          )}
          {sandboxId && !session && part.sandboxState && (
            <Button
              variant="outline"
              size="sm"
              className="pointer-coarse:h-11"
              aria-label={`Mostrar a sandbox: ${name}`}
              onClick={() => onShowSandbox(sandboxId)}
            >
              {suspended ? "Mostrar para retomar" : "Mostrar a sandbox"}
            </Button>
          )}
          {part.changeUrl && (
            <Button
              variant="outline"
              size="sm"
              className="pointer-coarse:h-11"
              nativeButton={false}
              render={<a href={part.changeUrl} target="_blank" rel="noreferrer" />}
            >
              <ExternalLinkIcon data-icon="inline-start" />
              Abrir o {request}
            </Button>
          )}
          {moves.finish && (
            <Button
              variant="ghost"
              size="sm"
              className="pointer-coarse:h-11"
              aria-label={`Dar por concluída: ${name}`}
              title={
                part.state === "failed"
                  ? "Para o trabalho que você terminou na sandbox. O branch da parte precisa ter sido enviado."
                  : "Para o agente que não avisa sozinho. O branch da parte precisa ter sido enviado."
              }
              disabled={move.isPending}
              onClick={() => run("finish")}
            >
              <CheckIcon data-icon="inline-start" />
              Dar por concluída
            </Button>
          )}
          {moves.retry &&
            (part.sandboxState || part.changeUrl ? (
              <ConfirmDeleteButton
                label={`Refazer: ${name}`}
                text="Refazer"
                icon={<RotateCcwIcon data-icon="inline-start" />}
                className=""
                disabled={move.isPending}
                title={`Refazer “${name}”?`}
                description={[
                  part.sandboxState && "A sandbox desta tentativa é apagada, com o que não foi enviado.",
                  part.changeUrl && `O ${request} já aberto continua aberto: feche-o se não servir mais.`,
                  "Outro agente recomeça do zero, em outro branch, e as outras partes seguem.",
                ]
                  .filter(Boolean)
                  .join(" ")}
                confirmLabel={part.sandboxState ? "Apagar e refazer" : "Refazer"}
                onConfirm={() => run("retry")}
              />
            ) : (
              <Button
                variant={worked ? "ghost" : "outline"}
                size="sm"
                className="pointer-coarse:h-11"
                aria-label={`Refazer: ${name}`}
                disabled={move.isPending}
                onClick={() => run("retry")}
              >
                <RotateCcwIcon data-icon="inline-start" />
                Refazer
              </Button>
            ))}
          {moves.skip && (
            <ConfirmDeleteButton
              label={`Seguir sem: ${name}`}
              text="Seguir sem ela"
              icon={<SkipForwardIcon data-icon="inline-start" />}
              className=""
              disabled={move.isPending}
              title={`Seguir sem “${name}”?`}
              description="O agente dela para, e a etapa final não junta o branch dela. As outras partes seguem. Dá para refazê-la enquanto as outras trabalham."
              confirmLabel="Seguir sem ela"
              onConfirm={() => run("skip")}
            />
          )}
          {move.isPending && <Spinner className="size-3.5" />}
        </div>
      </div>
    </article>
  )
}

/** Um texto que a pessoa lê se quiser. O de um agente nunca vira marcação nem link. */
function LongText({ label, text }: { label: string; text: string }) {
  return (
    <Collapsible className="min-w-0">
      <CollapsibleTrigger className="group/long flex items-center gap-1 rounded-sm text-xs text-muted-foreground outline-hidden hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring pointer-coarse:min-h-11">
        <ChevronRightIcon
          aria-hidden
          className="size-3.5 transition-transform duration-150 group-data-panel-open/long:rotate-90 motion-reduce:transition-none"
        />
        {label}
      </CollapsibleTrigger>
      <CollapsibleContent>
        <p className="max-w-prose py-1 pl-[1.125rem] text-sm wrap-anywhere whitespace-pre-wrap">{text}</p>
      </CollapsibleContent>
    </Collapsible>
  )
}
